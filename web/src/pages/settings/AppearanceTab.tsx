import { useState, type CSSProperties } from 'react'
import { useTranslation } from 'react-i18next'
import Icon, { type IconName } from '../../components/Icon'
import { getCurrentLanguage, setLanguage } from '../../i18n'
import {
  applyDensity,
  applyPalette,
  applyTheme,
  getStoredDensity,
  getStoredPalette,
  storeDensity,
  storePalette,
  storeTheme,
  type Density,
  type Palette,
  type ThemeMode,
} from '../../utils/theme'
import { setContextRailVisible, useContextRailVisible } from '../../hooks/contextRailLayout'
import s from './AppearanceTab.module.css'

interface Props {
  themeMode: ThemeMode
  onThemeChange: (mode: ThemeMode) => void
  showMessage: (msg: string) => void
}

const MODE_OPTIONS: { value: ThemeMode; labelKey: string; descKey: string }[] = [
  { value: 'light', labelKey: 'settings.themes.light', descKey: 'settings.themes.lightDesc' },
  { value: 'dark', labelKey: 'settings.themes.dark', descKey: 'settings.themes.darkDesc' },
  { value: 'system', labelKey: 'settings.themes.system', descKey: 'settings.themes.systemDesc' },
]

const PALETTE_OPTIONS: { value: Palette; labelKey: string; descKey: string }[] = [
  { value: 'graphite', labelKey: 'settings.palettes.graphite', descKey: 'settings.palettes.graphiteDesc' },
  { value: 'warm', labelKey: 'settings.palettes.warm', descKey: 'settings.palettes.warmDesc' },
]

const DENSITY_OPTIONS: { value: Density; labelKey: string; descKey: string }[] = [
  { value: 'comfortable', labelKey: 'settings.densities.comfortable', descKey: 'settings.densities.comfortableDesc' },
  { value: 'compact', labelKey: 'settings.densities.compact', descKey: 'settings.densities.compactDesc' },
]

const LANGUAGE_OPTIONS: { value: string; labelKey: string; glyph: string; descKey: string }[] = [
  { value: 'zh-CN', labelKey: 'settings.languageZh', glyph: 'ZH', descKey: 'settings.languageDesc' },
  { value: 'en', labelKey: 'settings.languageEn', glyph: 'EN', descKey: 'settings.languageDesc' },
]

const RAIL_OPTIONS: { value: boolean; labelKey: string; descKey: string; icon: IconName }[] = [
  { value: true, labelKey: 'settings.railShow', descKey: 'settings.railShowDesc', icon: 'panel-right' },
  { value: false, labelKey: 'settings.railHide', descKey: 'settings.railHideDesc', icon: 'close' },
]

/**
 * A miniature of the app drawn in one palette × mode combination.
 *
 * The colours come from the `--preview-*` catalog rather than the live
 * tokens: a swatch has to be able to show a combination that is not the
 * active one, or picking "dark" would repaint its own preview and the
 * comparison between the options collapses.
 */
function Swatch({ palette, mode }: { palette: Palette; mode: 'light' | 'dark' }) {
  const style = {
    '--pv-page': `var(--preview-${palette}-${mode}-page)`,
    '--pv-card': `var(--preview-${palette}-${mode}-card)`,
    '--pv-edge': `var(--preview-${palette}-${mode}-edge)`,
    '--pv-line': `var(--preview-${palette}-${mode}-line)`,
    '--pv-accent': `var(--preview-${palette}-${mode}-accent)`,
  } as CSSProperties
  return <div className={s.swatch} style={style} aria-hidden="true" />
}

export default function AppearanceTab({ themeMode, onThemeChange, showMessage }: Props) {
  const { t } = useTranslation()
  const [palette, setPalette] = useState<Palette>(getStoredPalette)
  const [density, setDensity] = useState<Density>(getStoredDensity)
  const railVisible = useContextRailVisible()
  const [language, setLanguageState] = useState(getCurrentLanguage)

  const handleModeChange = (mode: ThemeMode) => {
    onThemeChange(mode)
    storeTheme(mode)
    applyTheme(mode)
    showMessage(t('settings.themeApplied'))
  }

  const handlePaletteChange = (next: Palette) => {
    setPalette(next)
    storePalette(next)
    applyPalette(next)
    showMessage(t('settings.themeApplied'))
  }

  const handleDensityChange = (next: Density) => {
    setDensity(next)
    storeDensity(next)
    applyDensity(next)
    showMessage(t('settings.themeApplied'))
  }

  const handleRailChange = (visible: boolean) => {
    setContextRailVisible(visible)
    showMessage(t('settings.themeApplied'))
  }

  const handleLanguageChange = (next: string) => {
    setLanguage(next)
    setLanguageState(next)
    showMessage(t('settings.languageApplied'))
  }

  return (
    <div className="settings-section">
      {/* No heading and no intro line — the nav item says "外观" and the line
          above the panel said the same sentence about palettes, mode and
          density. The three group titles below are the real structure. */}
      <h3 className={s.groupTitle}>{t('settings.paletteTitle')}</h3>
      <p className={s.groupDesc}>{t('settings.paletteDesc')}</p>
      <div className={s.options} role="group" aria-label={t('settings.paletteTitle')}>
        {PALETTE_OPTIONS.map((opt) => (
          <button
            key={opt.value}
            className={palette === opt.value ? `${s.option} ${s.optionActive}` : s.option}
            aria-pressed={palette === opt.value}
            onClick={() => handlePaletteChange(opt.value)}
          >
            {/* Both modes side by side: a palette is a colour family, not a
                single screenshot, and the two differ in more than brightness. */}
            <div className={s.swatchPair}>
              <Swatch palette={opt.value} mode="light" />
              <Swatch palette={opt.value} mode="dark" />
            </div>            <div className={s.info}>
              <span className={s.label}>{t(opt.labelKey)}</span>
              <span className={s.desc}>{t(opt.descKey)}</span>
            </div>
          </button>
        ))}
      </div>

      <h3 className={s.groupTitle}>{t('settings.modeTitle')}</h3>
      <p className={s.groupDesc}>{t('settings.modeDesc')}</p>
      {/* Mode swatches are drawn in the selected palette — the question this
          group answers is what *this* palette looks like light or dark. */}
      <div className={s.options} role="group" aria-label={t('settings.modeTitle')}>
        {MODE_OPTIONS.map((opt) => (
          <button
            key={opt.value}
            className={themeMode === opt.value ? `${s.option} ${s.optionActive}` : s.option}
            aria-pressed={themeMode === opt.value}
            onClick={() => handleModeChange(opt.value)}
          >
            {opt.value === 'system' ? (
              <div className={s.swatchPair}>
                <Swatch palette={palette} mode="light" />
                <Swatch palette={palette} mode="dark" />
              </div>
            ) : (
              <div className={s.swatchSlot}>
                <Swatch palette={palette} mode={opt.value} />
              </div>
            )}
            <div className={s.info}>
              <span className={s.label}>{t(opt.labelKey)}</span>
              <span className={s.desc}>{t(opt.descKey)}</span>
            </div>
          </button>
        ))}
      </div>

      <h3 className={s.groupTitle}>{t('settings.densityTitle')}</h3>
      <p className={s.groupDesc}>{t('settings.densityDesc')}</p>
      <div className={s.options} role="group" aria-label={t('settings.densityTitle')}>
        {DENSITY_OPTIONS.map((opt) => (
          <button
            key={opt.value}
            className={density === opt.value ? `${s.option} ${s.optionActive}` : s.option}
            aria-pressed={density === opt.value}
            onClick={() => handleDensityChange(opt.value)}
          >
            {/* Fixed row heights per option, for the same reason the colour
                swatches are fixed: a preview that followed the active density
                would show both options identically. */}
            <div className={s.densityPreview} data-density={opt.value} aria-hidden="true">
              <span />
              <span />
              <span />
            </div>
            <div className={s.info}>
              <span className={s.label}>{t(opt.labelKey)}</span>
              <span className={s.desc}>{t(opt.descKey)}</span>
            </div>
          </button>
        ))}
      </div>

      <h3 className={s.groupTitle}>{t('settings.railTitle')}</h3>
      <p className={s.groupDesc}>{t('settings.railDesc')}</p>
      <div className={s.options} role="group" aria-label={t('settings.railTitle')}>
        {RAIL_OPTIONS.map((opt) => (
          <button
            key={String(opt.value)}
            className={railVisible === opt.value ? `${s.option} ${s.optionActive}` : s.option}
            aria-pressed={railVisible === opt.value}
            onClick={() => handleRailChange(opt.value)}
          >
            <div className={s.iconSlot}>
              <Icon name={opt.icon} size={18} />
            </div>
            <div className={s.info}>
              <span className={s.label}>{t(opt.labelKey)}</span>
              <span className={s.desc}>{t(opt.descKey)}</span>
            </div>
          </button>
        ))}
      </div>

      <h3 className={s.groupTitle}>{t('settings.languageTitle')}</h3>
      <p className={s.groupDesc}>{t('settings.languageDesc')}</p>
      <div className={s.options} role="group" aria-label={t('settings.languageTitle')}>
        {LANGUAGE_OPTIONS.map(opt => (
          <button
            key={opt.value}
            className={language === opt.value ? `${s.option} ${s.optionActive}` : s.option}
            aria-pressed={language === opt.value}
            onClick={() => handleLanguageChange(opt.value)}
          >
            <div className={s.swatchSlot}>
              <span className={s.langGlyph} aria-hidden="true">{opt.glyph}</span>
            </div>
            <div className={s.info}>
              <span className={s.label}>{t(opt.labelKey)}</span>
              <span className={s.desc}>{t(opt.descKey)}</span>
            </div>
          </button>
        ))}
      </div>
    </div>
  )
}
