import { useTranslation } from 'react-i18next'

export type Scope = 'week' | 'month' | 'all'

interface Props {
  scope: Scope
  onChange: (s: Scope) => void
}

const OPTIONS: Scope[] = ['week', 'month', 'all']

// A three-way time range for the project page.
//
// It used to be its own primitive (`.seg-chip` inside an ad-hoc wrapper with a
// local font-size override), which made it the second shape of "pick one of N"
// in the app — the dashboard's star filter and the knowledge page's kind filter
// already used the segmented control. It is that control now: the shared
// `.filter-toggle` trough with `.filter-btn` segments, so a range picker, a
// star filter and a date shortcut all look and behave the same.
export default function ScopeToggle({ scope, onChange }: Props) {
  const { t } = useTranslation()
  return (
    <div className="filter-toggle" role="group" aria-label={t('project.scope')}>
      {OPTIONS.map((opt) => (
        <button
          key={opt}
          type="button"
          className={`filter-btn ${scope === opt ? 'active' : ''}`}
          aria-pressed={scope === opt}
          onClick={() => onChange(opt)}
        >
          {t(`project.range${opt[0].toUpperCase()}${opt.slice(1)}`)}
        </button>
      ))}
    </div>
  )
}
