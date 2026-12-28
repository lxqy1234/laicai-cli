'use strict';

// Native acceptance. LAICAI_NPX_TLS_TEST=1 adds a local HTTPS npx test.
// Neither mode contacts GitHub or performs a desktop login.
// Both signing keys are generated for this process; only the public halves
// enter the temporary package and executable. No user's agent tree is touched.
const assert = require('node:assert/strict');
const { spawnSync } = require('node:child_process');
const { createHash, generateKeyPairSync, sign } = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const test = require('node:test');
const { targetFor, verifiedManifest, checkProgram, install } = require('./install.cjs');
const { version } = require('./package.json');

const windows = process.platform === 'win32';
const testTLS = process.env.LAICAI_NPX_TLS_TEST === '1';
const target = targetFor(process.platform, process.arch, os.machine());
const repository = path.resolve(__dirname, '..');

function descriptor(data) {
  return {size: data.length, sha256: createHash('sha256').update(data).digest('hex')};
}

function execute(file, args, cwd, env) {
  const result = spawnSync(file, args, {cwd, env, encoding: 'utf8', shell: false, windowsHide: true,
    timeout: 180000, stdio: ['ignore', 'pipe', 'pipe']});
  if (result.status !== 0) {
    // Do not post environment contents, absolute paths or command output to CI.
    const code = /"code":"([A-Z_]+)"/.exec(result.stderr || '')?.[1] || result.error?.code || result.status;
    throw new Error(path.basename(file) + ' failed: ' + code);
  }
  return result.stdout;
}

test('local npx entry, ephemeral signature and native Go install in an isolated user directory',
  {skip: !target && !testTLS && 'no native release target'}, async t => {
    assert.ok(target, 'native HTTPS test requested for an unsupported target');
    let explainedManagedSkills = false;
    t.mock.method(console, 'log', message => {
      // Keep local paths out of CI logs, but check the notice the user sees.
      if (message.startsWith('--cli-only') && message.includes('已受管')) explainedManagedSkills = true;
    });
    const root = fs.mkdtempSync(path.join(fs.realpathSync(os.tmpdir()), 'lc-native-'));
    t.after(() => fs.rmSync(root, {recursive: true, force: true, maxRetries: 3}));
    const pkg = path.join(root, 'bundle');
    const home = path.join(root, '模拟 用户');
    const local = path.join(home, 'Local');
    const codex = path.join(home, '独立 Agent');
    fs.mkdirSync(pkg);
    fs.mkdirSync(local, {recursive: true});
    const env = {
      PATH: process.env.PATH, HOME: home, USERPROFILE: home, CODEX_HOME: codex,
      LOCALAPPDATA: local, APPDATA: path.join(home, 'Roaming'), XDG_CACHE_HOME: path.join(home, 'cache'),
      TEMP: root, TMP: root, TMPDIR: root, npm_config_cache: path.join(root, 'npm-cache'),
      npm_config_userconfig: path.join(root, 'empty.npmrc'), npm_config_offline: 'true',
      npm_config_ignore_scripts: 'true', npm_config_update_notifier: 'false',
      GOPROXY: 'off', GOTOOLCHAIN: 'local', GOTELEMETRY: 'off', CGO_ENABLED: '0',
    };
    for (const key of ['SystemRoot', 'ComSpec', 'PATHEXT', 'WINDIR']) {
      if (windows && process.env[key]) env[key] = process.env[key];
    }
    const npm = (command, args, cwd = pkg) => windows
      ? execute(env.ComSpec, ['/d', '/c', command, ...args], cwd, env)
      : execute(command, args, cwd, env);
    const files = ['install.cjs', 'package.json', 'release.pub'];
    const [source] = JSON.parse(npm('npm', ['pack', '--dry-run', '--offline', '--json', '--ignore-scripts'], __dirname));
    assert.deepEqual(source.files.map(f => f.path).sort(), files);
    const {privateKey, publicKey} = generateKeyPairSync('ed25519');
    const pin = publicKey.export({format:'jwk'}).x;
    const pair = generateKeyPairSync('ed25519').publicKey.export({format:'jwk'}).x;
    for (const file of ['install.cjs', 'package.json']) {
      fs.copyFileSync(path.join(__dirname, file), path.join(pkg, file));
    }
    fs.writeFileSync(path.join(pkg, 'release.pub'), pin + '\n', {flag:'wx'});
    const checkNpx = testTLS && await require('./npx-https.cjs')(t, {root, pkg, env, version, target, execute});
    const [pack] = JSON.parse(npm('npm', ['pack', '--offline', '--json', '--ignore-scripts']));
    assert.deepEqual(pack.files.map(f => f.path).sort(), files);
    assert.equal(pack.filename, 'laicai-install-' + version + '.tgz');
    const help = npm('npx', ['-y', '--offline', '--ignore-scripts', '--strict-ssl=true', './' + pack.filename, '--help']);
    assert.match(help, /--recover/);

    // Reuse the populated toolchain caches only; Go must not fetch modules.
    const caches = execute('go', ['env', '-json', 'GOCACHE', 'GOMODCACHE', 'GOROOT'], repository, process.env);
    const name = 'laicai-cli-' + target.platform + (windows ? '.exe' : '');
    const exe = path.join(root, name);
    const prefix = 'github.com/lxqy1234/laicai-cli/';
    const flags = ['bootstrap.ReleaseKey=' + pin, 'internal/desktop.signerPublic=' + pair,
      'internal/version.CLI=' + version, 'internal/version.Skills=' + version, 'internal/version.Sequence=31'];
    execute('go', ['build', '-mod=readonly', '-trimpath', '-buildvcs=false',
      '-ldflags', flags.map(f => '-X ' + prefix + f).join(' '), '-o', exe, './cmd/laicai-cli'],
      repository, {...env, ...JSON.parse(caches)});

    const bytes = fs.readFileSync(exe);
    const archive = fs.readFileSync(path.join(pkg, pack.filename));
    const body = Buffer.from(JSON.stringify({
      schema: 1, repository: 'lxqy1234/laicai-cli', version, skillsVersion: version, protocol: '1.4.0',
      sequence: 31, commit: 'a'.repeat(64), notes: '合成离线验收', expiresAt: new Date(Date.now() + 600000).toISOString(),
      rollback: false, blockedVersions: [], bootstrap: descriptor(archive),
      artifacts: [{platform: target.platform, program: descriptor(bytes)}],
    }));
    const signature = sign(null, body, privateKey).toString('base64url');
    const {manifest, program} = verifiedManifest(body, signature, fs.readFileSync(path.join(pkg, 'release.pub'), 'utf8'), target.platform);
    checkProgram(bytes, program);
    if (checkNpx) await checkNpx({archive, body, signature, name, bytes});
    const base = windows ? path.join(local, 'Laicai') : path.join(home, '.laicai');
    const entry = windows ? path.join(base, 'bin', 'laicai-cli.exe') : path.join(home, '.local', 'bin', 'laicai-cli');
    const document = path.join(codex, 'skills', 'laicai-operations', 'SKILL.md');
    const run = (file, args, inherit) => {
      assert.ok(!inherit && (file === exe || file === entry), 'unexpected login or executable');
      // Keep the process-local environment explicit even on shared runners.
      const value = JSON.parse(execute(file, args, root, env));
      if (value.entry) assert.ok(value.entry === entry, 'entry escaped the temporary user directory');
      return value;
    };
    const apply = selection => install(exe, selection, manifest, pin, run);
    const configA = path.join(home, 'XDG 配置 A');
    const configB = path.join(home, 'XDG 配置 B');
    env.XDG_CONFIG_HOME = configA;
    await apply({agent: 'codex', 'dry-run': true});
    assert.ok(!fs.existsSync(base) && !fs.existsSync(entry) && !fs.existsSync(codex));
    const record = path.join(base, 'state.json');
    const saved = () => JSON.parse(fs.readFileSync(record, 'utf8'));
    await apply({'cli-only': true});
    assert.deepEqual(Object.keys(saved().hosts), []);
    await apply({agent: 'codex'});
    assert.ok(fs.existsSync(document));
    // Mirror the post-withdrawal state exercised with a signed update in Go.
    fs.writeFileSync(record, JSON.stringify({...saved(), sequence: 32}));
    fs.unlinkSync(document);
    env.XDG_CONFIG_HOME = configB;
    await apply({'cli-only': true});
    assert.ok(explainedManagedSkills && fs.existsSync(document));
    assert.deepEqual(Object.keys(saved().hosts), ['codex']);
    assert.equal(saved().sequence, 32);
    await apply({agent: 'workbuddy'});
    assert.deepEqual(Object.keys(saved().hosts).sort(), ['codex', 'workbuddy']);
    assert.equal(saved().sequence, 32);
    assert.ok(!fs.existsSync(configA) && !fs.existsSync(configB));
    const noTools = {...env, PATH: ''};
    assert.equal(execute(entry, ['--version'], root, noTools).trim(), 'laicai-cli ' + version);
    const demo = JSON.parse(execute(entry, ['query', 'realtime', '--demo', '--month', '2026-11'], root, noTools));
    assert.equal(demo.mode, 'demo');

    const state = fs.readFileSync(record, 'utf8');
    const pending = path.join(base, 'transaction.json');
    fs.writeFileSync(pending, JSON.stringify({id:'b'.repeat(24), previous:JSON.parse(state).transaction, changes:[]}), {flag:'wx'});
    await assert.rejects(apply({agent:'codex'}), /--recover/);
    assert.ok(fs.existsSync(pending));
    await apply({recover: true});
    assert.ok(!fs.existsSync(pending));
    assert.ok(fs.readFileSync(record, 'utf8') === state, 'recovery rewrote active state');
    await assert.rejects(apply({recover: true}), /NO_RECOVERY_PENDING/);
    fs.writeFileSync(document, '本机改动');
    await assert.rejects(apply({agent:'codex'}), /INSTALL_CONFLICT/);
    assert.equal(fs.readFileSync(document, 'utf8'), '本机改动');
  });
