// SkillPicker — the composer's skill entry point.
//
// Why a picker and not a row of chips: a chip list printed in the footer read
// as static text (11px, muted, next to the "Enter 发送" hint), so an installed
// package looked like it had no way to be used. The button sits INSIDE the
// input box next to the send control, so the affordance is where the action
// is, and the selected package is visible on the button itself instead of
// being inferred from a highlighted chip.
//
// The panel is fixed-positioned and measured from the trigger, because both
// console states clip their content (the idle body scrolls, the active body
// is overflow:hidden): an absolutely positioned panel inside the composer
// would be cut off by the input row in the docked state.
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import Icon from '../../components/Icon'
import type { SkillRecord } from '../../api/client'
import s from './SkillPicker.module.css'

interface Props {
  /** Enabled packages only — a disabled package cannot be injected. */
  skills: SkillRecord[]
  /** Currently selected package name, '' when none. */
  value: string
  onChange: (name: string) => void
  /** Opens the settings tab that manages the packages. */
  onManage?: () => void
}

export default function SkillPicker({ skills, value, onChange, onManage }: Props) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [pos, setPos] = useState({ bottom: 0, left: 0 })
  const triggerRef = useRef<HTMLButtonElement>(null)
  const panelRef = useRef<HTMLDivElement>(null)

  const selected = skills.find((sk) => sk.name === value)

  // Re-measure on open and on every scroll/resize: the composer moves
  // between the idle (centered) and docked (bottom bar) layouts, and a panel
  // anchored to a stale rect would hang in the middle of the page.
  useEffect(() => {
    if (!open) return
    const place = () => {
      const r = triggerRef.current?.getBoundingClientRect()
      if (!r) return
      setPos({
        bottom: Math.round(window.innerHeight - r.top + 8),
        left: Math.round(Math.min(r.left, window.innerWidth - 340)),
      })
    }
    place()
    window.addEventListener('resize', place)
    window.addEventListener('scroll', place, true)
    const onDown = (e: MouseEvent) => {
      const target = e.target as Node
      if (triggerRef.current?.contains(target) || panelRef.current?.contains(target)) return
      setOpen(false)
    }
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false)
    }
    document.addEventListener('mousedown', onDown)
    document.addEventListener('keydown', onKey)
    return () => {
      window.removeEventListener('resize', place)
      window.removeEventListener('scroll', place, true)
      document.removeEventListener('mousedown', onDown)
      document.removeEventListener('keydown', onKey)
    }
  }, [open])

  const pick = (name: string) => {
    onChange(name === value ? '' : name)
    setOpen(false)
  }

  if (skills.length === 0) return null

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        className={`${s.trigger} ${selected ? s.triggerOn : ''}`}
        onClick={() => setOpen((v) => !v)}
        aria-haspopup="listbox"
        aria-expanded={open}
        // The visible label changes to the selected package, so the action
        // ("pick a skill") has to stay in the accessible name — otherwise the
        // button announces only "codex-security-review" and a screen reader
        // never hears what pressing it does.
        aria-label={selected
          ? `${t('home.skillPickerTitle', { defaultValue: '选择技能' })}: ${selected.name}`
          : t('home.skillPickerTitle', { defaultValue: '选择技能' })}
        title={selected
          ? t('home.skillPickerTitle', { defaultValue: '选择技能' })
          : t('home.skillPicker', { defaultValue: '选用技能' })}
      >
        <Icon name="zap" size={12} />
        <span className={s.triggerLabel}>
          {selected ? selected.name : t('home.skillPicker', { defaultValue: '选用技能' })}
        </span>
      </button>

      {open && (
        <div
          ref={panelRef}
          className={s.panel}
          style={{ bottom: pos.bottom, left: pos.left }}
          role="listbox"
          aria-label={t('home.skillPickerTitle', { defaultValue: '选择技能' })}
        >
          <div className={s.panelHead}>
            {t('home.skillPickerTitle', { defaultValue: '选择技能' })}
          </div>
          {selected && (
            <button
              type="button"
              className={s.item}
              role="option"
              aria-selected={false}
              onClick={() => pick('')}
            >
              <span className={s.itemName}>{t('home.skillPickerNone', { defaultValue: '不使用技能' })}</span>
            </button>
          )}
          {skills.map((sk) => (
            <button
              key={sk.name}
              type="button"
              className={`${s.item} ${sk.name === value ? s.itemOn : ''}`}
              role="option"
              aria-selected={sk.name === value}
              onClick={() => pick(sk.name)}
            >
              <span className={s.itemName}>
                {sk.name}
                {!sk.allow_scripts && (
                  <span className={s.itemBadge}>{t('home.skillScriptsBlocked', { defaultValue: '脚本未授权' })}</span>
                )}
              </span>
              {sk.description && <span className={s.itemDesc}>{sk.description}</span>}
            </button>
          ))}
          <div className={s.panelFoot}>
            {onManage ? (
              <button type="button" className={s.manageBtn} onClick={onManage}>
                {t('home.skillPickerManage', { defaultValue: '在设置 → 技能包中管理' })}
              </button>
            ) : (
              t('home.skillPickerManage', { defaultValue: '在设置 → 技能包中管理' })
            )}
          </div>
        </div>
      )}
    </>
  )
}
