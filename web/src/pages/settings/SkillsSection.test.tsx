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
    listSkillPlans: vi.fn().mockResolvedValue([]),
    importSkillZip: vi.fn().mockResolvedValue(null),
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
  cleanupUnusedSkills, getSkillCleanupPolicy, importSkillZip, isDesktopRuntime,
  listSkillCleanupLog, listSkillFiles, listSkillPlans, listSkillRuns, listSkills,
  previewSkillCleanup, runSkillScript, setSkillCleanupPolicy, setSkillScriptsAllowed,
  skillBulkAction, toggleSkill, uninstallSkill,
} from '../../api/client'
import SkillsSection from './SkillsSection'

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
  importSkillZip, isDesktopRuntime, listSkills, listSkillRuns, toggleSkill,
  uninstallSkill, setSkillScriptsAllowed, listSkillFiles, runSkillScript,
  skillBulkAction, getSkillCleanupPolicy, setSkillCleanupPolicy,
  previewSkillCleanup, cleanupUnusedSkills, listSkillCleanupLog, listSkillPlans,
})

beforeEach(() => {
  vi.clearAllMocks()
  vi.spyOn(window, 'confirm').mockReturnValue(true)
  mocks.isDesktopRuntime.mockReturnValue(true)
  mocks.listSkills.mockResolvedValue([skill])
  mocks.listSkillRuns.mockResolvedValue([])
  mocks.listSkillPlans.mockResolvedValue([])
  mocks.importSkillZip.mockResolvedValue(skill)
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

describe('SkillsSection', () => {
  it('imports, toggles and confirms before uninstalling a skill package', async () => {
    const showMessage = vi.fn()
    render(<SkillsSection showMessage={showMessage} />)
    await screen.findByText('demo-skill')

    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsImport' }))
    await waitFor(() => expect(mocks.importSkillZip).toHaveBeenCalledTimes(1))
    expect(showMessage).toHaveBeenCalledWith('settings.skillsImported')

    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsDisable' }))
    await waitFor(() => expect(mocks.toggleSkill).toHaveBeenCalledWith('demo-skill', false))

    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsUninstall' }))
    await waitFor(() => expect(mocks.uninstallSkill).toHaveBeenCalledWith('demo-skill'))
    expect(window.confirm).toHaveBeenCalled()
  })

  it('disables import in browser mode', async () => {
    mocks.isDesktopRuntime.mockReturnValue(false)
    render(<SkillsSection showMessage={() => {}} />)
    await screen.findByText('settings.skillsDesktopOnly')
    expect((screen.getByRole('button', { name: 'settings.skillsImport' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('grants script permission, inspects files and runs a restricted script', async () => {
    mocks.listSkills
      .mockResolvedValueOnce([skill])
      .mockResolvedValue([{ ...skill, allow_scripts: true }])
    render(<SkillsSection showMessage={() => {}} />)
    await screen.findByText('demo-skill')

    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsScriptGrant' }))
    await waitFor(() => expect(mocks.setSkillScriptsAllowed).toHaveBeenCalledWith('demo-skill', true))

    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsFiles' }))
    await screen.findByText('scripts/plan.py')
    fireEvent.click(screen.getByText('scripts/plan.py'))

    fireEvent.change(screen.getByLabelText('settings.skillsRunArgs'), { target: { value: '--project pay' } })
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsRun' }))
    await waitFor(() => expect(mocks.runSkillScript).toHaveBeenCalledWith('demo-skill', 'scripts/plan.py', ['--project', 'pay']))
    expect(await screen.findByText('ok')).toBeTruthy()
  })

  it('supports batch selection and bulk maintenance', async () => {
    render(<SkillsSection showMessage={() => {}} />)
    await screen.findByText('demo-skill')

    fireEvent.click(screen.getByLabelText('settings.skillsSelectSkill demo-skill'))
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsBulkDisable' }))
    await waitFor(() => expect(mocks.skillBulkAction).toHaveBeenCalledWith('disable', ['demo-skill']))
  })

  it('saves cleanup policy, previews candidates and runs policy cleanup', async () => {
    mocks.previewSkillCleanup.mockResolvedValue([{
      name: 'demo-skill', description: 'Demo', enabled: false, allow_scripts: false,
      last_used_at: '', created_at: '', idle_days: 60, reason: 'idle 60 days',
    }])
    mocks.cleanupUnusedSkills.mockResolvedValue({
      cleaned: ['demo-skill'], trash_dir: '/tmp/skills-trash/20261229', failed: {},
    })
    render(<SkillsSection showMessage={() => {}} />)
    await screen.findByText('settings.skillsCleanupTitle')

    fireEvent.click(screen.getByLabelText('settings.skillsCleanupEnable'))
    fireEvent.change(screen.getByLabelText('settings.skillsCleanupIdleDays'), { target: { value: '60' } })
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsCleanupSave' }))
    await waitFor(() => expect(mocks.setSkillCleanupPolicy).toHaveBeenCalledWith({
      enabled: true, idle_days: 60, only_disabled: true, interval_hours: 24, whitelist: [],
    }))

    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsCleanupPreview' }))
    await screen.findByText(/settings\.skillsCleanupIdle/)
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsCleanupRun' }))
    await waitFor(() => expect(mocks.cleanupUnusedSkills).toHaveBeenCalledWith())
    expect(window.confirm).toHaveBeenCalled()
  })
})
