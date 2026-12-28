'use strict'
// Acceptance branch only. Do not stream test or child stdout to Actions.
const { spawn } = require('node:child_process')
const { createInterface } = require('node:readline')
const { mkdtempSync, rmSync } = require('node:fs')
const { join } = require('node:path')
const { tmpdir } = require('node:os')
const { platform, arch } = require('node:process')
const phase = process.argv[2]
if (platform !== 'win32' || arch !== 'x64' || !['full', 'quiet', 'overlap', 'cold'].includes(phase)) process.exit(2)

const status = { OK: 200, PAYMENT_REQUIRED: 402, RATE_LIMITED: 429, BI_QUERY_BUSY: 503 }
const family = { TestConcurrentReadProcesses: 'same', TestWindowsSerialReadProcesses: 'serial', TestWindowsMixedReadProcesses: 'mixed' }
const focus = [...Object.keys(family), 'TestWindowsPauseLockCompatibility', 'TestWindowsPauseFileInUse', 'TestFullDayPauseDuringPublication',
  'TestReadDuringPausePublication', 'TestReadPauseAcrossProcesses', 'TestReadPauseDeadlineConcurrentAndCorrupt',
  'TestConcurrentManualPauseTakesPriority', 'TestPauseWriteFailureKeepsOriginalServiceAdvice']
const full = ['TestReadOnlyFirstInstall', 'TestReadOnlyAgentRoot', 'TestLauncherCopyReleasesSourceBeforeMoveAndRemoval',
  'TestRepeatInstallPreservesRunningFiles', 'TestRacingInstallersCannotCommitTheSamePlanTwice',
  'TestSignedUpgradeAndRollbackWhileInUse', 'TestAccessColdStartCoalescesDirectoryOnly',
  'TestAccessSlowColdStartCoalescesDirectoryOnly', 'TestAccessBusyCatalogStopsLocally', 'TestBrowserCallback',
  'TestLoginWithNoBrowserUsesSignedDeviceChannel', 'TestDeviceLoginCancelsOnlyItsTicketWhenInterrupted',
  'TestDevicePollStopsOnTerminalSignals', 'TestLogoutReportsWhetherRevocationWasConfirmed']
const emit = data => console.log('WIN212 ' + JSON.stringify({phase, ...data}))
const intervals = { build: [], read: [] }
const slow = (events, key) => events.filter(e => e[1] === key).map(e => e[3]).sort((a, b) => a - b)
const pct = (vs, p) => vs.length ? vs[Math.ceil(vs.length * p / 100) - 1] : 0
const safe = n => /^Test[A-Za-z0-9_]+$/.test(n) ? n : 'OTHER'
async function suite(kind, count, extra, expected) {
  const go = spawn('go', ['test', '-json', '-timeout=6m', '-count=' + count, ...extra], {stdio: ['ignore', 'pipe', 'pipe']})
  let ok = true, invalidLines = 0, compiler = false, skips = 0, total = 0, failures = 0
  const passed = {}, groups = {}, all = [], errors = {}, samples = {}, slot = [0, 0, 0, 0], tries = []
  const refs = {}, current = new Map()
  let details = 0
  const result = new Promise(resolve => {
    go.once('error', () => resolve(-1))
    go.once('close', code => resolve(code))
  })
  go.stderr.on('data', () => { compiler = true })
  for await (const line of createInterface({input: go.stdout})) {
    let o
    try { o = JSON.parse(line) } catch { invalidLines++; continue }
    const name = o.Test || ''
    const [root, sub] = name.split('/')
    const mode = family[root], action = o.Action, output = o.Output || ''
    if (action === 'skip' && name) {
      if (!/^TestInstallationInstanceLeavesForeignAndBrokenFilesUntouched\/(public|read-only)$/.test(name)) {
        emit({kind, unexpectedSkip: safe(root)}); ok = false
      }
      skips++
    }
    if ((action === 'pass' || action === 'fail') && root && !sub) {
      total++
      if (action === 'pass') passed[root] = (passed[root] || 0) + 1
      else { failures++; emit({kind, failed: safe(root)}) }
    }
    if (!sub && (mode || root === 'TestSignedUpgradeAndRollbackWhileInUse')) {
      if (action === 'run') refs[root] = Date.parse(o.Time)
      if (['pass', 'fail'].includes(action)) {
        intervals[mode ? 'read' : 'build'].push([refs[root], Date.parse(o.Time)])
      }
    }
    if (!mode || (mode !== 'mixed' && !status[sub])) continue
    const label = mode + (status[sub] || '')
    if (action === 'run') current.set(name, {timings: [], counts: null, issues: []})
    const g = current.get(name)
    if (!g) continue
    const mark = output.match(/TRACE ([0-9]+|probe) ([a-z0-9]+) ([0-9]+) ([0-9]+) ([A-Z0-9]+)/)
    if (mark) {
      const [, child, step, at, us, code] = mark
      if (/^slot[0-3]$/.test(step)) slot[Number(step.slice(-1))]++
      if (/^tries\d+$/.test(step)) { tries.push(Number(step.slice(5))); continue }
      if (code !== 'OK') errors[step + ':' + code] = (errors[step + ':' + code] || 0) + 1
      const e = [child, step, Number(at), Number(us), code]
      g.timings.push(e); all.push(e)
    }
    const counts = output.match(/offered=(\d+) schema=(\d+) query=(\d+) peak=(\d+) local=(\d+)/)
    if (counts) g.counts = counts.slice(1).map(Number)
    if (output.includes('schema=4 query=2 local=1 unshared=0 retries=0')) g.counts = [5,4,2,4,1]
    const issue = output.match(/failed to share|case=(?:[0-9]+|probe) error=[A-Z_]+|SERIAL_FAILED|WRONG_[A-Z_]+|BARRIER_TIMEOUT|UNEXPECTED_HTTP|PROBE_SENT_HTTP|READ_GATE_UNAVAILABLE/)
    if (issue) g.issues.push(issue[0])
    if (!['pass', 'fail'].includes(action)) continue
    current.delete(name)
    const runs = groups[label] ||= {pass:0, fail:0, counts:{}}
    runs[action]++
    const key = g.counts ? g.counts.join('/') : 'missing'
    runs.counts[key] = (runs.counts[key] || 0) + 1
    const origin = Math.min(...g.timings.map(e => e[2]))
    const unusual = g.timings.some(e => e[4] !== 'OK' || (['rlock','wlock','whold','rhold'].includes(e[1]) && e[3] >= 100000))
    if ((action === 'fail' || unusual) && (details++ < 10 || action === 'fail' && details < 20)) {
      const stages = g.timings.filter(e => e[4] !== 'OK' || e[3] >= 5000 ||
        ['wlock','rlock','whold','rhold','rename','retry','covered'].includes(e[1]))
        .sort((a,b) => a[2]-b[2]).map(([id,step,at,us,code]) => [id,step,at-origin,us,code])
      emit({kind, label, result:action, counts:g.counts, issues:g.issues, stages})
    }
  }
  const exit = await result
  const missing = expected.filter(t => passed[t] !== count)
  if (kind !== 'builder') {
    for (const name of ['serial', 'same', 'mixed']) {
      const labels = name === 'mixed' ? [name] : Object.values(status).map(n => name + n)
      for (const label of labels) {
        if (groups[label]?.pass !== count || groups[label]?.counts.missing) ok = false
      }
    }
    for (const step of ['mkdir','rstat','wstat','rlock','wlock','open','acquire','rhold','whold','runlock','wunlock',
      'wload','rload','create','encode','close','rename','retry','covered','cleanup']) {
      const t = slow(all, step)
      if (t.length) samples[step] = [t.length,pct(t,50),pct(t,95),pct(t,100)]
    }
    tries.sort((a,b) => a-b)
    emit({kind, groups})
    emit({kind, errors, microseconds_n_p50_p95_max:samples, firstSlot:slot, tries:[tries.length,pct(tries,50),pct(tries,95),pct(tries,100)]})
  }
  if (exit !== 0 || failures || invalidLines || missing.length || !total) ok = false
  emit({kind, exit, ok, total, failures, missing, skips, invalidLines, compiler})
  if (!ok) process.exitCode = 1
}
// Reproduce the cold build of a native installer fixture, independently of
// the warmed Go cache used by the test binaries. No module downloads.
async function coldBuild() {
  const dir = mkdtempSync(join(tmpdir(), 'cli-cold-'))
  try {
    const start = Date.now()
    const go = spawn('go', ['build','-trimpath','-buildvcs=false','-o',join(dir,'check.exe'),'./cmd/laicai-cli'],
      {stdio:'ignore', env:{...process.env, GOCACHE:join(dir,'cache')}})
    const exit = await new Promise(resolve => {
      go.once('error', () => resolve(-1))
      go.once('close', code => resolve(code))
    })
    intervals.build.push([start,Date.now()])
    emit({kind:'coldBuild', exit, durationMs:Date.now()-start})
    if (exit !== 0) process.exitCode = 1
  } finally { rmSync(dir, {recursive:true, force:true, maxRetries:3}) }
}
;(async () => {
  if (phase === 'full') {
    await suite('all',1,['-skip=^TestNativeVaultRoundTrip$','./...'],[...full,...focus])
  } else {
    const jobs = []
    if (phase === 'cold') jobs.push(coldBuild())
    if (phase === 'overlap') {
      jobs.push(suite('builder',4,['-run=^TestSignedUpgradeAndRollbackWhileInUse$', './internal/install'],['TestSignedUpgradeAndRollbackWhileInUse']))
    }
    jobs.push(suite('focus',phase === 'quiet' ? 8 : 12,['-run=^(' + focus.join('|') + ')$','./internal/desktop'],focus))
    await Promise.all(jobs)
  }
  const {read,build} = intervals
  const overlap = read.filter(([a,b]) => build.some(([c,d]) => a < d && c < b)).length
  emit({readSuites:read.length, builds:build.length, overlappingReadSuites:overlap})
  if (['overlap','cold'].includes(phase) && !overlap) process.exitCode = 1
})().catch(() => { emit({error:'DRIVER'}); process.exitCode = 1 })
