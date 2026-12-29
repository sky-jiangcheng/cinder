// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'

vi.mock('../../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api/client')>()
  return {
    ...actual,
    isDesktopRuntime: vi.fn(() => true),
    listSkills: vi.fn().mockResolvedValue([]),
    listSkillRuns: vi.fn().mockResolvedValue([]),
    listSkillApprovals: vi.fn().mockResolvedValue([]),
    importSkillZip: vi.fn().mockResolvedValue(null),
    listLocalSkills: vi.fn().mockResolvedValue([]),
    installLocalSkill: vi.fn().mockResolvedValue(null),
    toggleSkill: vi.fn().mockResolvedValue(undefined),
    uninstallSkill: vi.fn().mockResolvedValue(undefined),
    setSkillScriptsAllowed: vi.fn().mockResolvedValue(undefined),
    listSkillFiles: vi.fn().mockResolvedValue([]),
    runSkillScript: vi.fn().mockResolvedValue(null),
    skillBulkAction: vi.fn(),
    getSkillCleanupPolicy: vi.fn(),
    setSkillCleanupPolicy: vi.fn(),
    previewSkillCleanup: vi.fn(),
    cleanupUnusedSkills: vi.fn(),
    listSkillCleanupLog: vi.fn(),
    pickPath: vi.fn().mockResolvedValue(''),
  }
})

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

import {
  cleanupUnusedSkills, getSkillCleanupPolicy, importSkillZip, installLocalSkill, isDesktopRuntime,
  listLocalSkills, listSkillCleanupLog, listSkillFiles, listSkillApprovals, listSkillRuns, listSkills,
  previewSkillCleanup, runSkillScript, setSkillCleanupPolicy, setSkillScriptsAllowed,
  skillBulkAction, toggleSkill, uninstallSkill,
} from '../../api/client'
import SkillsTab from './SkillsTab'

const skill = {
  name: 'demo-skill',
  description: 'Demo',
  version: '1.0.0',
  sha256: 'a'.repeat(64),
  enabled: true,
  allow_scripts: false,
  created_at: '',
  updated_at: '',
  last_used_at: '',
}

const policy = {
  enabled: false, idle_days: 30, only_disabled: true, interval_hours: 24, whitelist: [],
}

const mocks = vi.mocked({
  importSkillZip, installLocalSkill, isDesktopRuntime, listLocalSkills, listSkills, listSkillRuns, toggleSkill,
  uninstallSkill, setSkillScriptsAllowed, listSkillFiles, runSkillScript,
  skillBulkAction, getSkillCleanupPolicy, setSkillCleanupPolicy,
  previewSkillCleanup, cleanupUnusedSkills, listSkillCleanupLog, listSkillApprovals,
})

beforeEach(() => {
  vi.clearAllMocks()
  mocks.isDesktopRuntime.mockReturnValue(true)
  mocks.listSkills.mockResolvedValue([skill])
  mocks.listSkillRuns.mockResolvedValue([])
  mocks.listSkillApprovals.mockResolvedValue([])
  mocks.importSkillZip.mockResolvedValue(skill)
  mocks.listLocalSkills.mockResolvedValue([])
  mocks.installLocalSkill.mockResolvedValue(skill)
  mocks.toggleSkill.mockResolvedValue(undefined)
  mocks.uninstallSkill.mockResolvedValue(undefined)
  mocks.setSkillScriptsAllowed.mockResolvedValue(undefined)
  mocks.listSkillFiles.mockResolvedValue(['SKILL.md', 'scripts/plan.py'])
  mocks.runSkillScript.mockResolvedValue({
    skill: 'demo-skill', script: 'scripts/plan.py', args: ['--project', 'pay'],
    exit_code: 0, stdout: 'ok', stderr: '', duration_ms: 12, truncated: false, timed_out: false,
  })
  mocks.getSkillCleanupPolicy.mockResolvedValue(policy)
  mocks.setSkillCleanupPolicy.mockResolvedValue(policy)
  mocks.previewSkillCleanup.mockResolvedValue([])
  mocks.cleanupUnusedSkills.mockResolvedValue({ cleaned: [], trash_dir: '', failed: {} })
  mocks.listSkillCleanupLog.mockResolvedValue([])
  mocks.skillBulkAction.mockResolvedValue({ succeeded: ['demo-skill'], failed: {} })
})

describe('SkillsTab', () => {
  it('imports, toggles and two-click-confirms before uninstalling a skill package', async () => {
    const showMessage = vi.fn()
    render(<SkillsTab showMessage={showMessage} />)
    await screen.findByText('demo-skill')

    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsImport' }))
    await waitFor(() => expect(mocks.importSkillZip).toHaveBeenCalledTimes(1))
    expect(showMessage).toHaveBeenCalledWith('settings.skillsImported')

    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsDisable' }))
    await waitFor(() => expect(mocks.toggleSkill).toHaveBeenCalledWith('demo-skill', false))

    // First click only arms (no window.confirm in the desktop WebView), the
    // second within the reset window fires the uninstall.
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsUninstall' }))
    expect(mocks.uninstallSkill).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsUninstallArm' }))
    await waitFor(() => expect(mocks.uninstallSkill).toHaveBeenCalledWith('demo-skill'))
  })

  it('disables import in browser mode', async () => {
    mocks.isDesktopRuntime.mockReturnValue(false)
    render(<SkillsTab showMessage={() => {}} />)
    await screen.findAllByText('settings.skillsDesktopOnly')
    expect((screen.getByRole('button', { name: 'settings.skillsImport' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('scans local skill directories and installs a selected candidate', async () => {
    mocks.listLocalSkills.mockResolvedValueOnce([
      { name: 'alpha-skill', description: 'Alpha', version: '0.1.0', source: 'claude', source_path: '/u/.claude/skills/alpha-skill', installed: false },
      { name: 'demo-skill', description: 'Installed', version: '1.0.0', source: 'codex', source_path: '/u/.codex/skills/demo-skill', installed: true },
    ])
    render(<SkillsTab showMessage={() => {}} />)

    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsLocalScan' }))
    await screen.findByText('alpha-skill')

    const installButtons = screen.getAllByRole('button', { name: 'settings.skillsLocalInstall' })
    // The already-installed candidate's button is disabled; the new one is live.
    expect((installButtons[0] as HTMLButtonElement).disabled).toBe(false)
    expect((installButtons[1] as HTMLButtonElement).disabled).toBe(true)

    fireEvent.click(installButtons[0])
    await waitFor(() =>
      expect(mocks.installLocalSkill).toHaveBeenCalledWith('/u/.claude/skills/alpha-skill'))
  })

  it('grants script permission, inspects files and runs a restricted script', async () => {
    mocks.listSkills
      .mockResolvedValueOnce([skill])
      .mockResolvedValue([{ ...skill, allow_scripts: true }])
    render(<SkillsTab showMessage={() => {}} />)
    await screen.findByText('demo-skill')

    // Regression for the silent grant bug: the first click only arms — the
    // desktop WebView never shows window.confirm, which used to return false
    // and block the grant forever.
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsScriptGrant' }))
    expect(mocks.setSkillScriptsAllowed).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsScriptArm' }))
    await waitFor(() => expect(mocks.setSkillScriptsAllowed).toHaveBeenCalledWith('demo-skill', true))

    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsFiles' }))
    await screen.findByText('scripts/plan.py')
    fireEvent.click(screen.getByText('scripts/plan.py'))

    fireEvent.change(screen.getByLabelText('settings.skillsRunArgs'), { target: { value: '--project pay' } })
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsRun' }))
    await waitFor(() => expect(mocks.runSkillScript).toHaveBeenCalledWith('demo-skill', 'scripts/plan.py', ['--project', 'pay']))
    expect(await screen.findByText('ok')).toBeTruthy()
  })

  it('revokes script permission with a single click', async () => {
    mocks.listSkills.mockResolvedValue([{ ...skill, allow_scripts: true }])
    render(<SkillsTab showMessage={() => {}} />)
    // findByText would match both the row title and the plan-panel option
    // here, so wait for the revoke button itself.
    await screen.findByRole('button', { name: 'settings.skillsScriptRevoke' })
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsScriptRevoke' }))
    await waitFor(() => expect(mocks.setSkillScriptsAllowed).toHaveBeenCalledWith('demo-skill', false))
  })

  it('supports batch selection and bulk maintenance', async () => {
    render(<SkillsTab showMessage={() => {}} />)
    await screen.findByText('demo-skill')

    fireEvent.click(screen.getByLabelText('settings.skillsSelectSkill demo-skill'))
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsBulkDisable' }))
    await waitFor(() => expect(mocks.skillBulkAction).toHaveBeenCalledWith('disable', ['demo-skill']))

    // Bulk cleanup arms first, fires on the second click. Re-select: the
    // disable above succeeded and cleared the selection bar.
    fireEvent.click(screen.getByLabelText('settings.skillsSelectSkill demo-skill'))
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsBulkCleanup' }))
    expect(mocks.skillBulkAction).not.toHaveBeenCalledWith('cleanup', ['demo-skill'])
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsBulkCleanupArm' }))
    await waitFor(() => expect(mocks.skillBulkAction).toHaveBeenCalledWith('cleanup', ['demo-skill']))
  })

  it('saves cleanup policy, previews candidates and runs policy cleanup', async () => {
    mocks.previewSkillCleanup.mockResolvedValue([{
      name: 'demo-skill', description: 'Demo', enabled: false, allow_scripts: false,
      last_used_at: '', created_at: '', idle_days: 60, reason: 'idle 60 days',
    }])
    mocks.cleanupUnusedSkills.mockResolvedValue({
      cleaned: ['demo-skill'], trash_dir: '/tmp/skills-trash/20261229', failed: {},
    })
    render(<SkillsTab showMessage={() => {}} />)
    await screen.findByText('settings.skillsCleanupTitle')

    fireEvent.click(screen.getByLabelText('settings.skillsCleanupEnable'))
    fireEvent.change(screen.getByLabelText('settings.skillsCleanupIdleDays'), { target: { value: '60' } })
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsCleanupSave' }))
    await waitFor(() => expect(mocks.setSkillCleanupPolicy).toHaveBeenCalledWith({
      enabled: true, idle_days: 60, only_disabled: true, interval_hours: 24, whitelist: [],
    }))

    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsCleanupPreview' }))
    await screen.findByText(/settings\.skillsCleanupIdle/)
    // Two-click confirm: the first click arms, the second fires the cleanup.
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsCleanupRun' }))
    expect(mocks.cleanupUnusedSkills).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsCleanupArm' }))
    await waitFor(() => expect(mocks.cleanupUnusedSkills).toHaveBeenCalledWith())
  })
})
