// The map: OpenStreetMap-based tiles, each day's walking route in its own colour (the selected day
// on top, the others faint), numbered stops, the lunch place and the day's base.
import * as maplibregl from 'maplibre-gl'
import 'maplibre-gl/dist/maplibre-gl.css'
// The worker is a separate module that maplibre looks for next to its own file; the bundler moves
// that file, so the worker's address is given explicitly.
import workerUrl from 'maplibre-gl/dist/maplibre-gl-worker.mjs?url'
import type { Feature } from 'geojson'
import { useEffect, useRef } from 'react'
import { DAY_COLORS, type City, type Itinerary } from './api'

maplibregl.setWorkerUrl(workerUrl)

const STYLE = 'https://tiles.openfreemap.org/styles/positron'

// Without the tile server (offline), a plain background: the routes and stops still show.
const FALLBACK: maplibregl.StyleSpecification = {
  version: 8,
  sources: {},
  layers: [{ id: 'bg', type: 'background', paint: { 'background-color': '#eceae4' } }],
}

interface Props {
  city: City | null
  plan: Itinerary | null
  day: number
  focus: number | null // a stop index to fly to
  onPick: (stop: number) => void
}

export default function MapView({ city, plan, day, focus, onPick }: Props) {
  const box = useRef<HTMLDivElement>(null)
  const map = useRef<maplibregl.Map | null>(null)
  const markers = useRef<maplibregl.Marker[]>([])
  const ready = useRef(false)
  const pending = useRef<(() => void) | null>(null)

  useEffect(() => {
    if (!box.current) return
    const m = new maplibregl.Map({ container: box.current, style: STYLE, center: [12.4769, 41.8986], zoom: 13, attributionControl: { compact: true } })
    m.addControl(new maplibregl.NavigationControl({ showCompass: false }), 'top-right')
    let fellBack = false
    m.on('error', (e: maplibregl.ErrorEvent) => {
      if (!fellBack && !ready.current && String(e.error?.message ?? '').match(/style|fetch|Failed/i)) {
        fellBack = true
        m.setStyle(FALLBACK)
      }
    })
    m.on('load', () => {
      ready.current = true
      m.addSource('routes', { type: 'geojson', data: { type: 'FeatureCollection', features: [] } })
      m.addLayer({
        id: 'routes-other',
        type: 'line',
        source: 'routes',
        filter: ['!=', ['get', 'selected'], true],
        paint: { 'line-color': ['get', 'color'], 'line-width': 3, 'line-opacity': 0.25 },
        layout: { 'line-cap': 'round', 'line-join': 'round' },
      })
      m.addLayer({
        id: 'routes-selected',
        type: 'line',
        source: 'routes',
        filter: ['==', ['get', 'selected'], true],
        paint: { 'line-color': ['get', 'color'], 'line-width': 5, 'line-opacity': 0.9 },
        layout: { 'line-cap': 'round', 'line-join': 'round' },
      })
      pending.current?.()
      pending.current = null
    })
    map.current = m
    return () => m.remove()
  }, [])

  useEffect(() => {
    const m = map.current
    if (!m || !city) return
    m.fitBounds(
      [
        [city.bbox[1], city.bbox[0]],
        [city.bbox[3], city.bbox[2]],
      ],
      { padding: 20, duration: 0 },
    )
  }, [city])

  useEffect(() => {
    const m = map.current
    if (!m) return
    const draw = () => {
      const src = m.getSource('routes') as maplibregl.GeoJSONSource | undefined
      if (!src) return
      markers.current.forEach((x) => x.remove())
      markers.current = []
      if (!plan) {
        src.setData({ type: 'FeatureCollection', features: [] })
        return
      }
      const features: Feature[] = []
      plan.days.forEach((d, di) => {
        const color = DAY_COLORS[di % DAY_COLORS.length]
        const legs = [...d.stops.map((s) => s.leg).filter(Boolean), d.back_leg].filter(Boolean)
        for (const l of legs)
          features.push({
            type: 'Feature',
            properties: { color, selected: di === day },
            geometry: { type: 'LineString', coordinates: l!.coords },
          })
      })
      src.setData({ type: 'FeatureCollection', features })
      const d = plan.days[day]
      if (!d) return
      const color = DAY_COLORS[day % DAY_COLORS.length]
      const bounds = new maplibregl.LngLatBounds()
      const base = document.createElement('div')
      base.className = 'pin base'
      base.title = 'Start and end of the day'
      markers.current.push(new maplibregl.Marker({ element: base }).setLngLat([d.base[1], d.base[0]]).addTo(m))
      bounds.extend([d.base[1], d.base[0]])
      let n = 0
      d.stops.forEach((s, i) => {
        if (s.lunch) {
          if (s.restaurant) {
            const el = document.createElement('div')
            el.className = 'pin lunch'
            el.textContent = '🍝'
            el.title = `Lunch: ${s.restaurant.name}`
            markers.current.push(new maplibregl.Marker({ element: el }).setLngLat([s.restaurant.lon, s.restaurant.lat]).addTo(m))
          }
          return
        }
        n++
        const el = document.createElement('button')
        el.className = 'pin stop' + (s.done ? ' done' : '')
        el.style.background = color
        el.textContent = String(n)
        el.title = `${s.start} ${s.name}`
        el.onclick = () => onPick(i)
        markers.current.push(new maplibregl.Marker({ element: el }).setLngLat([s.lon!, s.lat!]).addTo(m))
        bounds.extend([s.lon!, s.lat!])
      })
      if (!bounds.isEmpty()) m.fitBounds(bounds, { padding: 60, maxZoom: 16, duration: 600 })
    }
    if (ready.current) draw()
    else pending.current = draw
  }, [plan, day, onPick])

  useEffect(() => {
    const m = map.current
    const s = focus !== null ? plan?.days[day]?.stops[focus] : undefined
    if (m && s?.lat && s.lon) m.flyTo({ center: [s.lon, s.lat], zoom: 16, duration: 600 })
  }, [focus, plan, day])

  return <div ref={box} className="map" />
}
