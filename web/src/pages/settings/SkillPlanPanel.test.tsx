// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'

vi.mock('../../api/client', () => ({
  prepareSkillPlan: vi.fn(),
  listSkillPlans: vi.fn(),
  confirmSkillPlan: vi.fn(),
  writeSkillReport: vi.fn(),
}))
vi.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}))

import {
  confirmSkillPlan, listSkillPlans, prepareSkillPlan, writeSkillReport,
  type SkillPlanRecord, type SkillRecord,
} from '../../api/client'
import SkillPlanPanel from './SkillPlanPanel'

const repo = 'pay\\pay-cbipay-third-api'
const planJSON = JSON.stringify({
  sheet: '分支清单', project: 'pay', status: 'awaiting_user_confirmation', network_accessed: false,
  workbook_sha256: 'a'.repeat(64),
  repositories: [{
    repo, local_path: '/ws/pay/pay-cbipay-third-api',
    target_branch: 'feature-cbipay-3.0.6', listed_actual_branch: 'master',
    branch_difference: true, branch_missing: false, git_exists: true,
  }],
})
const pending: SkillPlanRecord = {
  id: 7, skill: 'codex-security-review', project: 'pay', workbook: '/tmp/plan.xlsx',
  workbook_sha256: 'a'.repeat(64), plan_json: planJSON, status: 'pending',
  decision_json: '', report_dir: '', created_at: '', decided_at: '',
}
const approved: SkillPlanRecord = {
  ...pending, id: 8, status: 'approved',
  decision_json: JSON.stringify({
    approved: true, pull_latest: false, save_mode: 'snapshot',
    summary: '按清单分支审查', branches: { [repo]: 'feature-cbipay-3.0.6' },
  }),
}
const skills: SkillRecord[] = [{
  name: 'codex-security-review', description: '', version: '', sha256: 'b'.repeat(64),
  enabled: true, allow_scripts: true, created_at: '', updated_at: '',
}]
const mocks = vi.mocked({ prepareSkillPlan, listSkillPlans, confirmSkillPlan, writeSkillReport })

beforeEach(() => {
  vi.clearAllMocks()
  mocks.listSkillPlans.mockResolvedValue([pending])
  mocks.prepareSkillPlan.mockResolvedValue(pending)
  mocks.confirmSkillPlan.mockResolvedValue(approved)
  mocks.writeSkillReport.mockResolvedValue({
    dir: '/data/skill-reports/pay/20261229-150000-0',
    files: ['coverage.csv', 'findings.json', 'index.html', 'manifest.json'],
    manifest: '/data/skill-reports/pay/20261229-150000-0/manifest.json',
  })
})

describe('SkillPlanPanel', () => {
  it('requires explicit diff acknowledgement before approving a differing plan', async () => {
    render(<SkillPlanPanel skills={skills} showMessage={() => {}} />)
    await screen.findByText('settings.skillsPlanDiff')
    const approve = screen.getByRole('button', { name: 'settings.skillsPlanApprove' }) as HTMLButtonElement
    expect(approve.disabled).toBe(true)

    fireEvent.click(screen.getByLabelText('settings.skillsPlanAckDiff'))
    fireEvent.change(screen.getByLabelText('settings.skillsPlanSaveMode'), { target: { value: 'snapshot' } })
    fireEvent.change(screen.getByLabelText('settings.skillsPlanSummary'), { target: { value: '按清单分支审查' } })
    expect(approve.disabled).toBe(false)

    fireEvent.click(approve)
    await waitFor(() => expect(mocks.confirmSkillPlan).toHaveBeenCalledTimes(1))
    const [id, decision] = mocks.confirmSkillPlan.mock.calls[0]
    expect(id).toBe(7)
    expect(decision.ack_differences).toBe(true)
    expect((decision.branches as Record<string, string>)[repo]).toBe('feature-cbipay-3.0.6')
    expect(decision.save_mode).toBe('snapshot')
  })

  it('prepares a pending card and writes the four report files for an approved plan', async () => {
    mocks.listSkillPlans.mockResolvedValue([approved])
    render(<SkillPlanPanel skills={skills} showMessage={() => {}} />)
    await screen.findByText(/按清单分支审查/)

    fireEvent.change(screen.getByLabelText('settings.skillsPlanWorkbook'), { target: { value: '/tmp/plan.xlsx' } })
    fireEvent.change(screen.getByLabelText('settings.skillsPlanWorkspace'), { target: { value: '/ws' } })
    fireEvent.change(screen.getByLabelText('settings.skillsPlanProject'), { target: { value: 'pay' } })
    fireEvent.change(screen.getByLabelText('settings.skillsPlanSkill'), { target: { value: 'codex-security-review' } })
    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsPlanPrepare' }))
    await waitFor(() => expect(mocks.prepareSkillPlan).toHaveBeenCalledWith('codex-security-review', '/tmp/plan.xlsx', '/ws', 'pay'))

    fireEvent.click(screen.getByRole('button', { name: 'settings.skillsReportWrite' }))
    await waitFor(() => expect(mocks.writeSkillReport).toHaveBeenCalledWith(8, expect.any(String), '', ''))
    expect(await screen.findByText('/data/skill-reports/pay/20261229-150000-0')).toBeTruthy()
  })
})
