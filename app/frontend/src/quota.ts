import { Quota, RefreshQuota } from '../wailsjs/go/main/App'
import type { quota } from '../wailsjs/go/models'
import { language, lookup, say, worded, type Messages } from './i18n'
import { element } from './ui'

function period(minutes: number, q: Messages['quota']) {
  if (minutes % 1440 === 0) return q.days(minutes / 1440)
  if (minutes % 60 === 0) return q.hours(minutes / 60)
  return q.minutes(minutes)
}

function time(ms: number | null | undefined, q: Messages['quota']) {
  if (ms == null) return q.unknown
  return new Date(ms).toLocaleString(language(), { dateStyle: 'short', timeStyle: 'short' })
}

function bucket({ name, window_min, used_percent, resets_ms }: quota.Bucket) {
  const row = element('div', undefined, 'quota-row')
  row.append(worded('strong', ({ quota: q }) => {
    const duration = window_min == null ? '' : period(window_min, q)
    const label = name === 'weekly' ? q.weekly : name // Codex 기록의 주간 한도는 기간 없이 이 이름으로 온다
    return [label, duration].filter(Boolean).join(' · ') || q.unknown
  }))
  const usage = element('span', undefined, 'quota-usage')
  if (used_percent != null) {
    const bar = element('progress')
    bar.max = 100
    bar.value = used_percent
    bar.setAttribute('aria-hidden', 'true')
    usage.append(bar)
  }
  usage.append(worded('span', ({ quota: q }) => q.used + ' ' + (used_percent == null ? q.unknown : used_percent + '%')))
  row.append(usage, worded('span', ({ quota: q }) => q.reset + ' ' + time(resets_ms, q), 'quota-meta'))
  return row
}

// 오류 원문은 표시하지 않고 상태와 출처는 번역된 항목만 쓴다.
function agent({ agent, state, allowed, observed_ms, source, buckets }: quota.Agent) {
  const card = element('section', undefined, 'quota-agent')
  const heading = element('div', undefined, 'quota-line')
  heading.append(element('strong', agent === 'claude' ? 'Claude' : 'Codex'),
    worded('span', ({ quota: q }) => {
      const label = lookup(q.state, state) ?? q.unknown
      return state !== 'ok' && buckets.length ? label + ' · ' + q.previous : label
    }, state === 'ok' ? 'quota-ok' : 'quota-warning'))
  card.append(heading)
  if (allowed === false) card.append(worded('strong', m => m.quota.unavailable, 'quota-warning'))
  card.append(...buckets.map(bucket), worded('div', ({ quota: q }) =>
    q.updated + ' ' + time(observed_ms || null, q) + ' · ' + q.from + ' ' + (lookup(q.source, source) ?? q.unknown), 'quota-meta'))
  return card
}

export function quotaSection() {
  const box = element('fieldset', undefined, 'quota')
  const header = element('div', undefined, 'quota-line')
  const refresh = worded('button', m => m.quota.refresh)
  refresh.type = 'button'
  const status = element('div', undefined, 'quota-warning')
  status.setAttribute('role', 'status')
  const list = element('div')
  header.append(worded('span', m => m.quota.hint, 'quota-meta'), refresh)
  box.append(worded('legend', m => m.quota.title), header, status, list)

  let session = 0
  let read = 0
  let timer: number
  let refreshFailed = false
  function failed() {
    say(status, ({ quota: q }) => q.failed + (list.querySelector('.quota-row') ? ' ' + q.previous : ''))
  }

  async function cached() {
    const request = ++read
    try {
      const data = await Quota()
      if (request !== read) return
      list.replaceChildren(...data.map(agent))
      if (refreshFailed) failed()
      else say(status, '')
    } catch {
      if (request === read) failed()
    }
  }

  async function update(force: boolean) {
    const request = session
    refresh.disabled = true
    try {
      const data = await RefreshQuota(force)
      if (request !== session) return
      list.replaceChildren(...data.map(agent))
      read++ // 갱신 전에 읽기 시작한 보관 값은 버린다.
      refreshFailed = false
      say(status, '')
    } catch {
      if (request !== session) return
      refreshFailed = true
      failed()
    } finally {
      if (request === session) refresh.disabled = false
    }
  }
  refresh.onclick = () => void update(true)
  return {
    box,
    open() {
      refreshFailed = false
      list.replaceChildren()
      say(status, m => m.quota.loading)
      void cached()
      void update(false)
      timer = window.setInterval(cached, 60_000)
    },
    close() {
      window.clearInterval(timer)
      session++
      read++
    },
  }
}
