// The planning service's API (served by atlas-api; proxied by Vite in development).

export interface City {
  id: string
  name: string
  center: [number, number]
  bbox: [number, number, number, number]
  sights: number
}

export interface Constraints {
  days: number
  start_date: string
  day_start: string
  day_end: string
  budget: 'low' | 'medium' | 'high'
  max_walk_minutes: number
  pace: 'relaxed' | 'normal' | 'packed'
  interests: string[]
  avoid: string[]
  must_see: string[]
  skip: string[]
  morning: string[]
  lunch: boolean
  base: string
  rain_days: number[]
}

export interface Leg {
  coords: [number, number][]
  minutes: number
  metres: number
}

export interface Place {
  id: number
  name: string
  name_en: string
  lat: number
  lon: number
  category: string
  hours: string
  website: string
}

export interface Stop {
  place?: number
  name?: string
  lunch?: boolean
  arrive?: string
  start: string
  end: string
  walk_minutes?: number
  wait_minutes?: number
  indoor?: boolean
  hours_known?: boolean
  lat?: number
  lon?: number
  category?: string
  hours?: string
  fee?: string
  website?: string
  leg?: Leg
  restaurant?: Place
  done?: boolean
}

export interface Day {
  date: string
  rain: boolean
  base: [number, number]
  stops: Stop[]
  back_at: string
  back_leg?: Leg
  walking_minutes: number
  value: number
}

export interface Itinerary {
  id: string
  city: string
  request: string
  constraints: Constraints
  days: Day[]
  missed: { place: number; name: string; why: string }[] | null
  unknown_names: string[] | null
  notes: string[] | null
  value: number
  solver_ms: number
  model_ms: number
  history: string[] | null
}

export interface Change {
  rain_days?: number[]
  dry_days?: number[]
  skip?: string[]
  add?: string[]
  pace?: string
  max_walk_minutes?: number
  day_end?: string
  morning?: string[]
  avoid?: string[]
}

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const r = await fetch(path, {
    method,
    headers: body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  const data = await r.json().catch(() => ({}))
  if (!r.ok) throw new Error(data.error ?? `${r.status} ${r.statusText}`)
  return data as T
}

export const api = {
  health: () => call<{ ok: boolean; model: string; weather: boolean }>('GET', '/api/health'),
  cities: () => call<City[]>('GET', '/api/cities'),
  plan: (city: string, request: string) => call<Itinerary>('POST', '/api/plan', { city, request }),
  replan: (id: string, instruction: string, day: number, now: string) =>
    call<Itinerary>('POST', `/api/plans/${id}/replan`, { instruction, day, now }),
  edit: (id: string, change: Change, day: number, now: string) =>
    call<Itinerary>('POST', `/api/plans/${id}/edit`, { change: { max_walk_minutes: -1, ...change }, day, now }),
  weather: (id: string) =>
    call<{ days: { date: string; rain_chance: number; rain_mm: number; rainy: boolean; temp_max: number }[]; rainy_days: number[] }>(
      'GET',
      `/api/plans/${id}/weather`,
    ),
  icsUrl: (id: string) => `/api/plans/${id}/ics`,
}

export const CATEGORY_LABEL: Record<string, string> = {
  museum: 'Museum',
  gallery: 'Gallery',
  church: 'Church',
  ruins: 'Ancient site',
  palace: 'Palace',
  castle: 'Castle',
  viewpoint: 'Viewpoint',
  attraction: 'Sight',
  park: 'Park',
  monument: 'Monument',
  zoo: 'Zoo',
}

export const DAY_COLORS = ['#c2410c', '#1d4ed8', '#15803d', '#7e22ce', '#b45309', '#0f766e', '#be123c']
