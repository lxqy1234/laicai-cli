'use strict'
// Acceptance branch only. Do not stream test or child stdout to Actions.
const { spawn } = require('node:child_process')
const { createInterface } = require('node:readline')
const { mkdtempSync, rmSync } = require('node:fs')
const { join } = require('node:path')
const { tmpdir } = require('node:os')
const { platform, arch } = require('node:process')
const phase = process.argv[2]
if (platform !== 'win32' || arch !== 'x64' || !['full', 'quiet', 'overlap', 'cold', 'race', 'native'].includes(phase)) process.exit(2)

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
const intervals = { build: [], read: [], cases: [] }
const safe = n => /^Test[A-Za-z0-9_]+$/.test(n) ? n : 'OTHER'
async function suite(kind, count, extra, expected) {
  const go = spawn('go', ['test', '-json', '-timeout=6m', '-count=' + count, ...extra], {stdio: ['ignore', 'pipe', 'pipe']})
  let ok = true, invalidLines = 0, compiler = false, skips = 0, total = 0, failures = 0
  const passed = {}, groups = {}
  const refs = {}, current = new Map()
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
    if (action === 'run') current.set(name, {started: Date.parse(o.Time), counts: null, issues: []})
    const g = current.get(name)
    if (!g) continue
    const counts = output.match(/offered=(\d+) schema=(\d+) query=(\d+) peak=(\d+) local=(\d+)/)
    if (counts) g.counts = counts.slice(1).map(Number)
    if (output.includes('schema=4 query=2 local=1 unshared=0 retries=0')) g.counts = [5,4,2,4,1]
    const issue = output.match(/failed to share|case=(?:[0-9]+|probe) error=[A-Z_]+|SERIAL_FAILED|WRONG_[A-Z_]+|BARRIER_TIMEOUT|UNEXPECTED_HTTP|PROBE_SENT_HTTP|READ_GATE_UNAVAILABLE/)
    if (issue) g.issues.push(issue[0])
    if (!['pass', 'fail'].includes(action)) continue
    current.delete(name)
    intervals.cases.push([label, g.started, Date.parse(o.Time)])
    const runs = groups[label] ||= {pass:0, fail:0, counts:{}}
    runs[action]++
    const key = g.counts ? g.counts.join('/') : 'missing'
    runs.counts[key] = (runs.counts[key] || 0) + 1
    if (action === 'fail') emit({kind, label, result:action, counts:g.counts, issues:g.issues})
  }
  const exit = await result
  const missing = expected.filter(t => passed[t] !== count)
  if (kind !== 'builder' && kind !== 'vault') {
    for (const name of ['serial', 'same', 'mixed']) {
      const labels = name === 'mixed' ? [name] : Object.values(status).map(n => name + n)
      for (const label of labels) {
        if (groups[label]?.pass !== count || groups[label]?.counts.missing) ok = false
      }
    }
    emit({kind, groups})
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
  if (phase === 'full' || phase === 'race') {
    const flags = phase === 'race' ? ['-race'] : []
    await suite('all',1,[...flags, '-skip=^TestNativeVaultRoundTrip$','./...'],[...full,...focus])
  } else if (phase === 'native') {
    await suite('vault',1,['-run=^TestNativeVaultRoundTrip$', './internal/desktop'],['TestNativeVaultRoundTrip'])
  } else {
    const jobs = []
    if (phase === 'cold') jobs.push(coldBuild())
    if (phase === 'overlap') {
      jobs.push(suite('builder',4,['-run=^TestSignedUpgradeAndRollbackWhileInUse$', './internal/install'],['TestSignedUpgradeAndRollbackWhileInUse']))
    }
    jobs.push(suite('focus',phase === 'quiet' ? 8 : 12,['-run=^(' + focus.join('|') + ')$','./internal/desktop'],focus))
    await Promise.all(jobs)
  }
  const {read,build,cases} = intervals
  const overlaps = (a,b) => build.some(([c,d]) => a < d && c < b)
  const overlap = read.filter(([a,b]) => overlaps(a,b)).length
  const caseOverlap = {}
  for (const [label,a,b] of cases) {
    if (overlaps(a,b)) caseOverlap[label] = (caseOverlap[label] || 0) + 1
  }
  emit({readSuites:read.length, builds:build.length, overlappingReadSuites:overlap, caseOverlap})
  if (['overlap','cold'].includes(phase) &&
      ['same402','same429','same503'].some(label => !caseOverlap[label])) process.exitCode = 1
})().catch(() => { emit({error:'DRIVER'}); process.exitCode = 1 })
