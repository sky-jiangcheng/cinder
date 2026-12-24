// api/downloadStatus.test.ts — the dismiss/come-back lifecycle of the
// download surfaces. The component suite (UpdateDownloadUI.test.tsx) covers
// the wiring against a mocked client; these tests cover the store's own
// rules: a dismissal hides both surfaces, and a phase change forgets it so
// the next attempt is visible again.

import { beforeEach, describe, expect, it, vi } from 'vitest'
import {
  beginUpdateDownload,
  dismissDownloadUI,
  getDownloadSnapshot,
  openDownloadModal,
  syncDownloadState,
} from './downloadStatus'
import { startUpdateDownload, updateDownloadState } from './endpoints'
import type { DownloadState } from './types'

vi.mock('./endpoints', () => ({
  cancelUpdateDownload: vi.fn(),
  startUpdateDownload: vi.fn(),
  updateDownloadState: vi.fn(),
}))

function stateOf(phase: DownloadState['phase'], extra: Partial<DownloadState> = {}): DownloadState {
  return {
    phase,
    version: '2.57.0',
    file_name: 'cinder-darwin-arm64.dmg',
    downloaded: 0,
    total: 12 * 1024 * 1024,
    speed: 0,
    remaining_seconds: -1,
    path: '',
    error: '',
    checksum_verified: false,
    installer_ejected: false,
    ...extra,
  }
}

describe('download surface lifecycle', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  // Reaching a running phase starts the 400 ms progress poll; ending the
  // test on idle stops it again, so no timer outlives a test.
  async function stopPollingAtIdle() {
    vi.mocked(updateDownloadState).mockResolvedValue(stateOf('idle'))
    await syncDownloadState()
  }

  it('dismiss closes both the modal and the corner card', async () => {
    vi.mocked(updateDownloadState).mockResolvedValue(stateOf('failed', { error: 'stream error' }))
    await syncDownloadState()
    openDownloadModal()
    expect(getDownloadSnapshot().modalOpen).toBe(true)

    dismissDownloadUI()
    expect(getDownloadSnapshot().modalOpen).toBe(false)
    expect(getDownloadSnapshot().cardDismissed).toBe(true)
  })

  it('a phase change un-dismisses the card, so the next attempt is visible', async () => {
    vi.mocked(updateDownloadState).mockResolvedValue(stateOf('failed', { error: 'stream error' }))
    await syncDownloadState()
    dismissDownloadUI()
    expect(getDownloadSnapshot().cardDismissed).toBe(true)

    // A retry here — or a download started in another window — flips the
    // phase back to running; the card must come back for it.
    vi.mocked(updateDownloadState).mockResolvedValue(stateOf('running', { downloaded: 1024 }))
    await syncDownloadState()
    expect(getDownloadSnapshot().cardDismissed).toBe(false)

    await stopPollingAtIdle()
  })

  it('a fresh download starts with the modal open and no stale dismissal', async () => {
    vi.mocked(updateDownloadState).mockResolvedValue(stateOf('failed', { error: 'stale' }))
    await syncDownloadState()
    dismissDownloadUI()

    vi.mocked(startUpdateDownload).mockResolvedValue(undefined)
    vi.mocked(updateDownloadState).mockResolvedValue(stateOf('running', { downloaded: 1024 }))
    await beginUpdateDownload('https://example.com/cinder.dmg', 'cinder.dmg', 'sha256', '2.57.0')
    expect(getDownloadSnapshot().modalOpen).toBe(true)
    expect(getDownloadSnapshot().cardDismissed).toBe(false)

    await stopPollingAtIdle()
  })
})
