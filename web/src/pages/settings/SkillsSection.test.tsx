// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'

vi.mock('../../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api/client')>()
  return {
    ...actual,
    isDesktopRuntime: vi.fn(() => true),
    listSkills: vi.fn().mockResolvedValue([]),
    importSkillZip: vi.fn().mockResolvedValue(null),
    toggleSkill: vi.fn().mockResolvedValue(undefined),
    uninstallSkill: vi.fn().mockResolvedValue(undefined),
  }
})

vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

import { importSkillZip, isDesktopRuntime, listSkills, toggleSkill, uninstallSkill } from '../../api/client'
import SkillsSection from './SkillsSection'

const skill = {
  name: 'demo-skill',
  description: 'Demo',
  version: '1.0.0',
  sha256: 'a'.repeat(64),
  enabled: true,
  created_at: '',
  updated_at: '',
}

const mocks = vi.mocked({ importSkillZip, isDesktopRuntime, listSkills, toggleSkill, uninstallSkill })

beforeEach(() => {
  vi.clearAllMocks()
  mocks.isDesktopRuntime.mockReturnValue(true)
  mocks.listSkills.mockResolvedValue([skill])
  mocks.importSkillZip.mockResolvedValue(skill)
  mocks.toggleSkill.mockResolvedValue(undefined)
  mocks.uninstallSkill.mockResolvedValue(undefined)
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
})
