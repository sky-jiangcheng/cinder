// components/WeeklyDigest.tsx — the subscription card at the top of the inbox.
//
// Every item is a link to the page that owns it. This card never becomes a
// second workflow: acknowledging it only moves the "seen week" marker, and
// the underlying handoffs / pages / findings stay where they were edited.

import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import {
  DIGEST_SOURCES,
  digestWeekStart,
  isDigestUnread,
  loadDigest,
  onDigestChange,
  readDigestConfig,
  writeDigestConfig,
  type Digest,
  type DigestConfig,
  type DigestSource,
} from '../api/digest'
import s from './WeeklyDigest.module.css'

export default function WeeklyDigest() {
  const { t } = useTranslation()
  const [cfg, setCfg] = useState<DigestConfig>(readDigestConfig)
  const [digest, setDigest] = useState<Digest | null>(null)

  useEffect(() => {
    // Re-read when another surface (the rail dot or a second tab) flips it.
    return onDigestChange(() => setCfg(readDigestConfig()))
  }, [])

  useEffect(() => {
    let alive = true
    loadDigest().then(d => { if (alive) setDigest(d) })
    return () => { alive = false }
  }, [])

  const patch = (next: Partial<DigestConfig>) => {
    const merged = { ...cfg, ...next }
    writeDigestConfig(merged)
    setCfg(merged)
  }

  const toggleSource = (key: DigestSource) => {
    const sources = cfg.sources.includes(key)
      ? cfg.sources.filter(k => k !== key)
      : DIGEST_SOURCES.filter(k => k === key || cfg.sources.includes(k))
    patch({ sources })
  }

  const unread = digest !== null && isDigestUnread(cfg, digest)

  return (
    <section className={s.card} aria-label={t('digest.title')}>
      <div className={s.head}>
        <div>
          <h2 className={s.title}>{t('digest.title')}</h2>
          <p className={s.desc}>{t('digest.desc')}</p>
        </div>
        <label className={s.toggle}>
          <input
            type="checkbox"
            checked={cfg.enabled}
            onChange={e => patch({ enabled: e.target.checked })}
          />
          <span>{t('digest.enable')}</span>
        </label>
      </div>

      {cfg.enabled && (
        <>
          <div className={s.sources}>
            {DIGEST_SOURCES.map(k => (
              <label key={k} className={s.source}>
                <input
                  type="checkbox"
                  checked={cfg.sources.includes(k)}
                  onChange={() => toggleSource(k)}
                />
                <span>{t(`digest.source.${k}`)}</span>
              </label>
            ))}
          </div>

          {digest && (
            <div className={s.groups}>
              {DIGEST_SOURCES.filter(k => cfg.sources.includes(k)).map(k => (
                <div key={k} className={s.group}>
                  <h3 className={s.groupTitle}>
                    {t(`digest.source.${k}`)} <span className={s.count}>{digest.items[k].length}</span>
                  </h3>
                  {digest.items[k].length === 0 ? (
                    <p className={s.empty}>{t('digest.empty')}</p>
                  ) : (
                    <ul className={s.list}>
                      {digest.items[k].slice(0, 5).map(item => (
                        <li key={item.key}>
                          <Link to={item.to} title={item.title}>{item.title}</Link>
                          {item.detail && <small>{item.detail}</small>}
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              ))}
            </div>
          )}

          {unread && (
            <button
              type="button"
              className={`btn btn-sm ${s.markRead}`}
              onClick={() => patch({ seen: digest?.weekStart ?? digestWeekStart() })}
            >
              {t('digest.markRead')}
            </button>
          )}
        </>
      )}
    </section>
  )
}
