// The README's screenshots, taken from the running app (atlas-api with the web build, and the
// language model) by a headless Edge or Chrome over the DevTools protocol:
//
//   node scripts/screenshots.mjs [browser.exe] [http://127.0.0.1:8720]
//
// It types a request, plans it, then replans the first day with "plouă azi" at 11:00.
import { spawn } from 'node:child_process'
import { mkdtempSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'

const browser = process.argv[2] ?? 'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe'
const app = process.argv[3] ?? 'http://127.0.0.1:8720'
const port = 9333
const request = '2 zile la Roma, muzee dimineața, vreau neapărat Pantheonul și Colosseumul, maxim 15 minute de mers între obiective'

const proc = spawn(browser, [
  '--headless=new', `--remote-debugging-port=${port}`, '--window-size=1400,860', '--hide-scrollbars',
  `--user-data-dir=${mkdtempSync(join(tmpdir(), 'atlas-shot-'))}`, 'about:blank',
], { stdio: 'ignore' })

const sleep = (ms) => new Promise((r) => setTimeout(r, ms))
let target
for (let i = 0; i < 50 && !target; i++) {
  await sleep(200)
  try {
    target = (await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()).find((t) => t.type === 'page')
  } catch { /* not up yet */ }
}
if (!target) throw new Error('the browser did not start')

const ws = new WebSocket(target.webSocketDebuggerUrl)
await new Promise((r) => ws.addEventListener('open', r, { once: true }))
let next = 0
const pending = new Map()
ws.addEventListener('message', (e) => {
  const m = JSON.parse(e.data)
  if (m.id && pending.has(m.id)) {
    pending.get(m.id)(m)
    pending.delete(m.id)
  }
})
const send = (method, params = {}) =>
  new Promise((resolve, reject) => {
    const id = ++next
    pending.set(id, (m) => (m.error ? reject(new Error(`${method}: ${m.error.message}`)) : resolve(m.result)))
    ws.send(JSON.stringify({ id, method, params }))
  })
const js = async (expression) => (await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })).result.value
const waitFor = async (expression, what, ms = 60000) => {
  for (let t = 0; t < ms; t += 250) {
    if (await js(expression)) return
    await sleep(250)
  }
  throw new Error(`timed out waiting for ${what}`)
}
// React listens to the native setter plus an input event.
const setValue = (selector, value) =>
  js(`(() => {
    const el = document.querySelector(${JSON.stringify(selector)})
    const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype
    Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, ${JSON.stringify(value)})
    el.dispatchEvent(new Event('input', { bubbles: true }))
  })()`)
const click = (text) =>
  js(`[...document.querySelectorAll('button')].find((b) => b.textContent.trim() === ${JSON.stringify(text)}).click()`)
const shot = async (file) => {
  await sleep(4000) // map tiles
  const { data } = await send('Page.captureScreenshot', { format: 'png' })
  writeFileSync(file, Buffer.from(data, 'base64'))
  console.log(file)
}

await send('Page.enable')
await send('Runtime.enable')
await send('Emulation.setDeviceMetricsOverride', { width: 1400, height: 860, deviceScaleFactor: 1, mobile: false })
await send('Page.navigate', { url: app })
await waitFor(`!!document.querySelector('textarea')`, 'the page')
await setValue('textarea', request)
await click('Plan my trip')
await waitFor(`document.body.innerText.includes('back at')`, 'the plan')
await shot('docs/plan.png')

await setValue('input[aria-label="Current time"]', '11:00')
await setValue('.replan input:not(.time-input)', 'plouă azi')
await click('Replan')
await waitFor(`document.body.innerText.includes('☔')`, 'the replanned day')
await shot('docs/replan.png')

ws.close()
proc.kill()
