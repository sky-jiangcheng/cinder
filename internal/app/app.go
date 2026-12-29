// Package app is the shared binding surface: every exported method on App is
// callable from a frontend. Methods are one-to-three-line delegations to
// internal/service — all business logic lives there and is shared with the
// CLI and MCP server.
//
// Two binders consume this surface. The desktop Wails runtime binds it
// directly, and the headless HTTP bridge reflects over the same object
// (internal/httpapi/rpc.go), so the two can never drift apart.
//
// This package must not import the Wails runtime. cmd/server links it, and a
// Wails import here drags the whole webview frontend stack (13 packages) into
// a binary that never opens a window. The two UI side effects — emitting an
// event, opening a URL in the system browser — are therefore injected
// (WithEmitter / WithOpener), and their Wails implementations live in the
// desktop entry point.
package app

import (
	"context"
	"log"

	"repotory/internal/service"
	"repotory/internal/writerapi"
)

// Emitter delivers a UI event (name plus payload) to the runtime that asked
// for the work.
type Emitter func(ctx context.Context, event string, data any)

// Opener opens a URL in the user's system browser.
type Opener func(ctx context.Context, rawURL string)

// Picker opens a native file dialog and returns the selected path, or "" when
// the user cancels. Like Opener it lives at the desktop entry point so this
// package never imports the Wails runtime.
type Picker func(ctx context.Context, title, filter, pattern string, dir bool) (string, error)

// Option configures an App at construction time.
type Option func(*App)

// WithEmitter sets the UI event sink. Without one, events are dropped.
func WithEmitter(e Emitter) Option {
	return func(a *App) { a.emit = e }
}

// WithOpener sets the system-browser opener. Without one, OpenBrowserURL
// reports that it is unavailable outside the desktop runtime.
func WithOpener(o Opener) Option {
	return func(a *App) { a.open = o }
}

// WithPicker sets the native file picker. Without one, ImportSkillZip reports
// that the desktop file dialog is unavailable.
func WithPicker(p Picker) Option {
	return func(a *App) { a.picker = p }
}

// App is the main application struct whose public methods are exposed to the
// frontend via Wails Bind. The ctx is set during OnStartup.
type App struct {
	ctx    context.Context
	svc    *service.Service
	emit   Emitter
	open   Opener
	picker Picker
	// writers carries the single-writer contract (ADR-0058). Nil on the
	// desktop binary — it IS the writer by construction and every binding
	// executes locally. The headless server installs one, and the
	// write-classified bindings then route by DecideWrite: forward the
	// catalogue-covered ops, refuse the human-gate writes it must not run
	// behind the elected writer.
	writers *writerapi.Manager
}

// New creates a new App backed by the given service.
func New(svc *service.Service, opts ...Option) *App {
	a := &App{svc: svc}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// WithWriter installs the single-writer contract. Called by the headless
// server after its Manager is elected; the desktop never calls it.
func WithWriter(m *writerapi.Manager) Option {
	return func(a *App) { a.writers = m }
}

// context returns the runtime context when one exists, else background: the
// forwarded writes must cancel with the request lifecycle that started them.
func (a *App) context() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

// Service exposes the underlying service (used by main for lifecycle calls).
func (a *App) Service() *service.Service { return a.svc }

// emitEvent delivers an event to the UI runtime, if there is one. A headless
// App has no runtime to deliver to, so the event is dropped — the same
// outcome the old nil-ctx check produced.
func (a *App) emitEvent(event string, data any) {
	if a.emit == nil || a.ctx == nil {
		return
	}
	a.emit(a.ctx, event, data)
}

// startup is called at application startup: it wires the import-event
// forwarder (service → UI event) and initialises the service runtime.
// Exported because Wails options require a package-level callable; guarded
// against double invocation via sync.Once in the service.
func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx
	a.svc.SetImportEventHandler(func(payload service.ImportEventPayload) {
		a.emitEvent("import.completed", payload)
	})
	a.svc.Startup()
}

// Shutdown is called when the application exits.
func (a *App) Shutdown(_ context.Context) {
	a.svc.Shutdown()
	if err := a.svc.Close(); err != nil {
		log.Printf("close database: %v", err)
	}
}

// Health returns a health-check payload for the frontend.
func (a *App) Health() map[string]any { return a.svc.Health() }
