import { useCallback, useEffect, useMemo, useState } from 'react'
import { api, CATEGORY_LABEL, DAY_COLORS, type City, type Itinerary, type Stop } from './api'
import MapView from './MapView'

const EXAMPLES: Record<string, string[]> = {
  rome: [
    '3 zile în Roma, buget mediu, nu vreau să merg mai mult de 20 de minute între obiective, muzee dimineața',
    'One relaxed day, ancient Rome and good views, no churches, must see the Colosseum',
    '2 zile, artă și parcuri, pornim de la Fontana di Trevi, fără prânz',
  ],
  bucharest: [
    '2 zile în București, muzee dimineața, maxim 15 minute pe jos între obiective',
    'One day, parks and palaces, must see the Palace of the Parliament',
  ],
}

function fmtDate(d: string) {
  return new Date(d + 'T12:00:00').toLocaleDateString(undefined, { weekday: 'short', day: 'numeric', month: 'short' })
}

function nowHHMM() {
  const d = new Date()
  return `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`
}

function Summary({ p }: { p: Itinerary }) {
  const c = p.constraints
  const chips = [
    `${c.days} ${c.days === 1 ? 'day' : 'days'}`,
    `${c.day_start}–${c.day_end}`,
    `${c.budget} budget`,
    `${c.pace} pace`,
    c.max_walk_minutes ? `≤ ${c.max_walk_minutes} min between places` : 'no walking limit',
    ...c.morning.map((m) => `${CATEGORY_LABEL[m] ?? m}s in the morning`),
    ...c.interests.map((m) => `+ ${CATEGORY_LABEL[m] ?? m}`),
    ...c.avoid.map((m) => `no ${CATEGORY_LABEL[m] ?? m}`),
    ...c.must_see.map((m) => `★ ${m}`),
    ...c.skip.map((m) => `✕ ${m}`),
    c.lunch ? 'lunch break' : 'no lunch',
    ...(c.base ? [`from ${c.base}`] : []),
    ...c.rain_days.map((d) => `rain on day ${d}`),
  ]
  return (
    <div className="chips" aria-label="What Atlas understood">
      {chips.map((x) => (
        <span key={x} className="chip">
          {x}
        </span>
      ))}
    </div>
  )
}

function StopCard({ s, n, color, onSkip, onMust, onFocus }: { s: Stop; n: number; color: string; onSkip: () => void; onMust: () => void; onFocus: () => void }) {
  if (s.lunch)
    return (
      <li className="stop lunch">
        <span className="time">{s.start}</span>
        <div>
          <strong>Lunch</strong>
          {s.restaurant ? <span className="muted"> · {s.restaurant.name}</span> : <span className="muted"> · somewhere nearby</span>}
        </div>
      </li>
    )
  return (
    <li className={'stop' + (s.done ? ' done' : '')}>
      {!!s.walk_minutes && (
        <div className="walk">
          🚶 {s.walk_minutes} min{s.leg ? ` · ${(s.leg.metres / 1000).toFixed(1)} km` : ''}
          {!!s.wait_minutes && s.wait_minutes > 0 && <span className="muted"> · waits {s.wait_minutes} min for opening</span>}
        </div>
      )}
      <span className="time">
        {s.start}
        <br />
        <span className="muted">{s.end}</span>
      </span>
      <div className="body">
        <button className="link name" onClick={onFocus}>
          <span className="num" style={{ background: color }}>
            {n}
          </span>
          {s.name}
        </button>
        <div className="meta muted">
          {CATEGORY_LABEL[s.category ?? ''] ?? s.category} · {s.indoor ? 'indoors' : 'outdoors'}
          {s.hours ? ` · ${s.hours}` : s.hours_known === false ? ' · hours unknown (assumed 9–18)' : ''}
          {s.fee === 'yes' ? ' · paid' : s.fee === 'no' ? ' · free' : ''}
        </div>
        {!s.done && (
          <div className="actions">
            <button className="small" onClick={onSkip} title="Leave it out and plan again">
              Skip
            </button>
            <button className="small" onClick={onMust} title="Keep it whatever happens">
              ★ Must see
            </button>
          </div>
        )}
      </div>
    </li>
  )
}

export default function App() {
  const [cities, setCities] = useState<City[]>([])
  const [cityId, setCityId] = useState('rome')
  const [request, setRequest] = useState(EXAMPLES.rome[0])
  const [plan, setPlan] = useState<Itinerary | null>(null)
  const [day, setDay] = useState(0)
  const [focus, setFocus] = useState<number | null>(null)
  const [busy, setBusy] = useState('')
  const [error, setError] = useState('')
  const [change, setChange] = useState('')
  const [now, setNow] = useState(nowHHMM())
  const [weatherOn, setWeatherOn] = useState(false)
  const [forecast, setForecast] = useState<string>('')

  useEffect(() => {
    api.cities().then(setCities).catch((e) => setError(String(e)))
    api.health().then((h) => setWeatherOn(h.weather)).catch(() => {})
  }, [])

  const city = useMemo(() => cities.find((c) => c.id === cityId) ?? null, [cities, cityId])

  async function run(label: string, f: () => Promise<Itinerary>) {
    setBusy(label)
    setError('')
    try {
      const p = await f()
      setPlan(p)
      setDay((d) => Math.min(d, p.days.length - 1))
      setFocus(null)
    } catch (e) {
      setError(String(e))
    } finally {
      setBusy('')
    }
  }

  const doPlan = () => run('Reading your request and planning…', () => api.plan(cityId, request))
  const doReplan = () => {
    if (!plan || !change.trim()) return
    run('Replanning…', () => api.replan(plan.id, change, day, now))
    setChange('')
  }
  const edit = (c: Parameters<typeof api.edit>[1]) => plan && run('Replanning…', () => api.edit(plan.id, c, day, now))
  const onPick = useCallback((i: number) => setFocus(i), [])

  async function checkWeather() {
    if (!plan) return
    setBusy('Asking Open-Meteo…')
    try {
      const w = await api.weather(plan.id)
      setForecast(
        w.days.map((d) => `${fmtDate(d.date)}: ${d.rain_chance}% rain, ${d.rain_mm} mm, ${Math.round(d.temp_max)}°`).join(' · '),
      )
      if (w.rainy_days.length) edit({ rain_days: w.rainy_days })
    } catch (e) {
      setError(String(e))
    } finally {
      setBusy('')
    }
  }

  const d = plan?.days[day]
  let n = 0
  return (
    <div className="app">
      <aside>
        <header>
          <h1>Atlas</h1>
          <select value={cityId} onChange={(e) => (setCityId(e.target.value), setRequest(EXAMPLES[e.target.value]?.[0] ?? ''), setPlan(null))}>
            {cities.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name} ({c.sights} places)
              </option>
            ))}
          </select>
        </header>
        <label className="ask">
          <span className="muted">Say what you want, in Romanian or English</span>
          <textarea value={request} onChange={(e) => setRequest(e.target.value)} rows={3} />
        </label>
        <div className="examples">
          {(EXAMPLES[cityId] ?? []).map((x) => (
            <button key={x} className="example" onClick={() => setRequest(x)}>
              {x}
            </button>
          ))}
        </div>
        <button className="primary" onClick={doPlan} disabled={!!busy || !request.trim()}>
          Plan my trip
        </button>
        {busy && <p className="muted">{busy}</p>}
        {error && <p className="error">{error}</p>}

        {plan && (
          <>
            <Summary p={plan} />
            {plan.notes?.map((x) => (
              <p key={x} className="note">
                {x}
              </p>
            ))}
            {!!plan.unknown_names?.length && <p className="note">Not found on the map: {plan.unknown_names.join(', ')}.</p>}
            <nav className="days">
              {plan.days.map((x, i) => (
                <button key={x.date} className={i === day ? 'active' : ''} onClick={() => (setDay(i), setFocus(null))} style={{ borderColor: DAY_COLORS[i % DAY_COLORS.length] }}>
                  Day {i + 1}
                  <span className="muted"> {fmtDate(x.date)}</span>
                  {x.rain && ' ☔'}
                </button>
              ))}
            </nav>
            {d && (
              <>
                <p className="muted">
                  {d.stops.filter((s) => !s.lunch).length} places · {d.walking_minutes} min walking · back at {d.back_at}
                </p>
                <ol className="stops">
                  {d.stops.map((s, i) => {
                    if (!s.lunch) n++
                    return (
                      <StopCard
                        key={i}
                        s={s}
                        n={n}
                        color={DAY_COLORS[day % DAY_COLORS.length]}
                        onFocus={() => setFocus(i)}
                        onSkip={() => s.name && edit({ skip: [s.name] })}
                        onMust={() => s.name && edit({ add: [s.name] })}
                      />
                    )
                  })}
                </ol>
              </>
            )}
            <div className="replan">
              <label>
                <span className="muted">Something changed?</span>
                <input
                  value={change}
                  onChange={(e) => setChange(e.target.value)}
                  onKeyDown={(e) => e.key === 'Enter' && doReplan()}
                  placeholder="plouă azi · skip the Pantheon · we start later · slower pace"
                />
              </label>
              <div className="row">
                <span className="muted">
                  on day {day + 1}, now
                </span>
                <input className="time-input" value={now} onChange={(e) => setNow(e.target.value)} aria-label="Current time" />
                <button onClick={doReplan} disabled={!!busy || !change.trim()}>
                  Replan
                </button>
              </div>
            </div>
            <div className="row">
              <a className="button" href={api.icsUrl(plan.id)}>
                Export to calendar (.ics)
              </a>
              {weatherOn && (
                <button onClick={checkWeather} disabled={!!busy}>
                  Check the forecast
                </button>
              )}
            </div>
            {forecast && <p className="muted small">{forecast}</p>}
            <p className="faint small">
              Planned in {Math.round(plan.solver_ms)} ms{plan.model_ms ? `, understood in ${(plan.model_ms / 1000).toFixed(1)} s` : ''}. Walking times on
              OpenStreetMap streets; hours as mapped there — check before you go.
            </p>
          </>
        )}
      </aside>
      <MapView city={city} plan={plan} day={day} focus={focus} onPick={onPick} />
    </div>
  )
}
