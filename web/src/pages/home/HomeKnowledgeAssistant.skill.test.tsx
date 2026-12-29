// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { fireEvent, screen, waitFor } from '@testing-library/react'
import { renderReady } from '../../test/renderReady'

vi.mock('../../api/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../../api/client')>()
  return {
    ...actual,
    getConfig: vi.fn(),
    listAllTags: vi.fn(),
    listSkills: vi.fn(),
    askAIWithEvidenceStream: vi.fn(),
  }
})

const mockT = (key: string, opts?: { defaultValue?: string }) => opts?.defaultValue ?? key
vi.mock('react-i18next', () => ({ useTranslation: () => ({ t: mockT }) }))

import { getConfig, listAllTags, listSkills, askAIWithEvidenceStream } from '../../api/client'
import HomeKnowledgeAssistant from './HomeKnowledgeAssistant'

const skill = {
  name: 'codex-security-review',
  description: '安全审查',
  version: '',
  sha256: 'a'.repeat(64),
  enabled: true,
  allow_scripts: false,
  created_at: '',
  updated_at: '',
  last_used_at: '',
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(getConfig).mockResolvedValue({
    config: { ai_chat_base_url: 'http://localhost/v1', ai_chat_model: 'm' },
    scan_roots: [],
  })
  vi.mocked(listAllTags).mockResolvedValue([])
  vi.mocked(listSkills).mockResolvedValue([skill])
  vi.mocked(askAIWithEvidenceStream).mockImplementation(() => () => {})
})

// The skill entry point has to be INSIDE the composer, not printed as a row
// of chips in the footer: a footer chip list read as static text, so an
// installed package looked like it had no way to be used.
describe('HomeKnowledgeAssistant skill picker', () => {
  it('offers the installed package from the composer and sends it with the question', async () => {
    await renderReady(
      <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
    )

    const trigger = await screen.findByRole('button', { name: '选择技能' })
    expect(trigger.getAttribute('aria-expanded')).toBe('false')

    fireEvent.click(trigger)
    const option = await screen.findByRole('option', { name: /codex-security-review/ })
    fireEvent.click(option)

    await waitFor(() => expect(trigger.textContent).toContain('codex-security-review'))

    const input = screen.getByRole('textbox')
    fireEvent.change(input, { target: { value: '审查一下' } })
    fireEvent.keyDown(input, { key: 'Enter' })

    await waitFor(() => {
      expect(askAIWithEvidenceStream).toHaveBeenCalled()
      // The selected package travels as the last argument so the backend can
      // inject its SKILL.md.
      const call = vi.mocked(askAIWithEvidenceStream).mock.calls[0]
      expect(call[call.length - 1]).toBe('codex-security-review')
    })
  })

  it('shows no picker when no package is enabled', async () => {
    vi.mocked(listSkills).mockResolvedValue([])
    await renderReady(
      <HomeKnowledgeAssistant active projects={[]} onToast={vi.fn()} onGoToSettings={vi.fn()} />,
    )
    await waitFor(() => expect(listSkills).toHaveBeenCalled())
    expect(screen.queryByRole('button', { name: '选择技能' })).toBeNull()
  })
})
