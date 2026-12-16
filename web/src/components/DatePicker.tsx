import { useTranslation } from 'react-i18next'
import { getToday, getYesterday } from '../utils/dates'
import s from './DatePicker.module.css'

interface Props {
  value: string
  onChange: (date: string) => void
}

function DatePicker({ value, onChange }: Props) {
  const { t } = useTranslation()
  const today = getToday()
  const yesterday = getYesterday()

  return (
    <div className={s.datePicker} role="group" aria-label={t('common.date', { defaultValue: 'Date' })}>
      {/* Two shortcuts into one date field, so they are one segmented control
          — the same primitive the dashboard uses for "全部 / 关注" and the
          knowledge page for "全部 / 知识 / 其他".

          They used to be `.seg-chip`: a bare transparent button whose only
          sign of life was a hover fill. On a light theme that is a word that
          happens to be clickable; nothing on screen says "pick a day". Inside
          the trough the group reads as a choice, and the selected segment is a
          fill rather than an outline. */}
      <div className="filter-toggle">
        <button
          className={`filter-btn ${value === yesterday ? 'active' : ''}`}
          aria-pressed={value === yesterday}
          onClick={() => onChange(yesterday)}
        >
          {t('common.yesterday')}
        </button>
        <button
          className={`filter-btn ${value === today ? 'active' : ''}`}
          aria-pressed={value === today}
          onClick={() => onChange(today)}
        >
          {t('common.today')}
        </button>
      </div>
      <input
        type="date"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        aria-label={t('common.date', { defaultValue: 'Date' })}
        className={`form-input date-input ${s.dateInput}`}
      />
    </div>
  )
}

export default DatePicker
