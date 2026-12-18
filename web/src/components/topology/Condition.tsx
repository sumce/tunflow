import { useId, useEffect } from 'react'
import { useI18n } from '../../i18n/useI18n'
import { condition, isIP, type Rule, setKinds, type MatchSet, type SetKind } from '../../lib/policy'

const countries =
  'AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW'.split(
    ' ',
  )
const directions = [
  'source',
  'destination',
  'domain',
  'suffix',
  'keyword',
  'geoip',
  ...setKinds,
] as const
export function CountryList() {
  const { locale } = useI18n()
  const names = new Intl.DisplayNames([locale], { type: 'region' })
  const en = new Intl.DisplayNames(['en'], { type: 'region' })
  return (
    <datalist id="tf-regions">
      {countries.map((code) => (
        <option key={code} value={code}>
          {names.of(code)} {locale === 'zh-CN' ? en.of(code) : ''}
        </option>
      ))}
    </datalist>
  )
}
export function Condition({
  rule,
  sets,
  patch,
  compact = false,
  focus = false,
  done,
}: {
  sets?: MatchSet[]
  rule: Rule
  patch: (r: Partial<Rule>) => void
  compact?: boolean
  focus?: boolean
  done?: () => void
}) {
  const { t } = useI18n()
  const id = useId()
  // A new controlled node is hidden until React Flow measures it.
  useEffect(() => {
    if (!focus) return
    const input = document.getElementById(id)
    if (!input) return
    let frame = 0
    const activate = () => {
      if (getComputedStyle(input).visibility === 'hidden') {
        frame = requestAnimationFrame(activate)
      } else input.focus({ preventScroll: true })
    }
    activate()
    return () => cancelAnimationFrame(frame)
  }, [id, focus])
  const ip = isIP(rule)
  const geo = rule.direction === 'geoip'
  const set = setKinds.includes(rule.direction as SetKind)
  const label = ip ? t('canvas.address') : geo ? t('canvas.country') : t(`canvas.${rule.direction}`)
  return (
    <div
      className={compact ? 'tf-quick nodrag nowheel' : 'tf-fields'}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget)) done?.()
      }}
      onKeyDown={(e) => {
        e.stopPropagation()
        if (e.key === 'Enter' || e.key === 'Escape') done?.()
      }}
    >
      <label>
        {!compact && t('canvas.match')}
        <select
          aria-label={t('canvas.match')}
          value={rule.direction}
          onChange={(e) => {
            const direction = e.target.value as Rule['direction']
            const sameKind =
              !set &&
              !setKinds.includes(direction as SetKind) &&
              ip === (direction === 'source' || direction === 'destination') &&
              geo === (direction === 'geoip')
            patch({ direction, ...(sameKind ? {} : { cidr: '', value: undefined }) })
            if (setKinds.includes(direction as SetKind) && compact) done?.()
            else document.getElementById(id)?.focus()
          }}
        >
          {directions.map((d) => (
            <option value={d} key={d}>
              {t(d === 'device' ? 'canvas.deviceSet' : `canvas.${d}`)}
            </option>
          ))}
        </select>
      </label>
      <label>
        {!compact && label}
        {set ? (
          <select id={id} value={rule.value ?? ''} onChange={(e) => patch({ value: e.target.value })}>
            <option value="">{t('canvas.newSet')}</option>
            {sets
              ?.filter((s) => s.kind === rule.direction)
              .map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
          </select>
        ) : (
          <input
            id={id}
            spellCheck={false}
            autoComplete="off"
            aria-label={label}

            list={geo ? 'tf-regions' : undefined}
            placeholder={label}
            maxLength={ip ? 64 : 253}
            value={condition(rule)}
            onChange={(e) => {
              const next = e.target.value
              patch(
                ip
                  ? { cidr: next }
                  : { value: geo && countries.includes(next.toUpperCase()) ? next.toUpperCase() : next },
              )
            }}
          />
        )}
      </label>
      {!compact && !ip && !set && <p>{t(geo ? 'canvas.geoHint' : 'canvas.domainHint')}</p>}
    </div>
  )
}
