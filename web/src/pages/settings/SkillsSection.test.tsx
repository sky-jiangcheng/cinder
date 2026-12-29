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
  }
})

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

import {
  importSkillZip, isDesktopRuntime, listSkillFiles, listSkillRuns, listSkills,
  runSkillScript, setSkillScriptsAllowed, toggleSkill, uninstallSkill,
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
}

const mocks = vi.mocked({
  importSkillZip, isDesktopRuntime, listSkills, listSkillRuns, toggleSkill,
  uninstallSkill, setSkillScriptsAllowed, listSkillFiles, runSkillScript,
})

beforeEach(() => {
  vi.clearAllMocks()
  mocks.isDesktopRuntime.mockReturnValue(true)
  mocks.listSkills.mockResolvedValue([skill])
  mocks.listSkillRuns.mockResolvedValue([])
  mocks.importSkillZip.mockResolvedValue(skill)
  mocks.toggleSkill.mockResolvedValue(undefined)
  mocks.uninstallSkill.mockResolvedValue(undefined)
  mocks.setSkillScriptsAllowed.mockResolvedValue(undefined)
  mocks.listSkillFiles.mockResolvedValue(['SKILL.md', 'scripts/plan.py'])
  mocks.runSkillScript.mockResolvedValue({
    skill: 'demo-skill', script: 'scripts/plan.py', args: ['--project', 'pay'],
    exit_code: 0, stdout: 'ok', stderr: '', duration_ms: 12, truncated: false, timed_out: false,
  })
})

describe('SkillsSection', () => {
  it('imports, toggles and uninstalls a skill package', async () => {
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
  })

  it('disables import in browser mode', async () => {
    mocks.isDesktopRuntime.mockReturnValue(false)
    render(<SkillsSection showMessage={() => {}} />)
    await screen.findByText('settings.skillsDesktopOnly')
    expect((screen.getByRole('button', { name: 'settings.skillsImport' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('grants script permission, inspects files and runs a restricted script', async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(true)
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
})
