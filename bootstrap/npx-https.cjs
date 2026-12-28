'use strict';

// Test-only loopback release. The shipping package does not include this file.
const assert = require('node:assert/strict');
const {execFile, spawnSync} = require('node:child_process');
const {once} = require('node:events');
const fs = require('node:fs');
const https = require('node:https');
const path = require('node:path');

const windows = process.platform === 'win32';
const shells = windows ? ['CMD', 'PowerShell 5.1'] : process.platform === 'darwin' ? ['Bash', 'Zsh'] : ['Bash'];

function certificate(root, env) {
  // Both PEM blocks leave OpenSSL over a pipe; only the public certificate
  // goes into the test directory. Never put the private key into an assertion.
  const result = spawnSync('openssl', ['req', '-new', '-x509', '-newkey', 'ec', '-pkeyopt',
    'ec_paramgen_curve:P-256', '-nodes', '-config', '-', '-days', '1', '-keyout', '-', '-out', '-'], {
    cwd: root, env, encoding: 'utf8', windowsHide: true, timeout: 15000,
    input: '[req]\nprompt=no\ndistinguished_name=dn\nx509_extensions=ext\n[dn]\nCN=localhost\n[ext]\nsubjectAltName=IP:127.0.0.1\n',
  });
  const key = result.stdout?.match(/-----BEGIN (?:EC )?PRIVATE KEY-----[\s\S]+?-----END (?:EC )?PRIVATE KEY-----/u)?.[0];
  const cert = result.stdout?.match(/-----BEGIN CERTIFICATE-----[\s\S]+?-----END CERTIFICATE-----/u)?.[0];
  assert.ok(result.status === 0 && key && cert, 'OpenSSL with EC and req support is required');
  fs.writeFileSync(path.join(root, 'local.crt'), cert + '\n', {flag:'wx'});
  return {key, cert};
}

function launch(shell, env, preview) {
  const flags = ['-y', '--strict-ssl=true', '--ignore-scripts'];
  const args = ['--agent', 'codex'];
  if (preview) args.push('--dry-run');
  let command;
  if (shell === 'PowerShell 5.1') {
    const ps = path.join(env.SystemRoot, 'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe');
    command = [ps, ['-NoProfile', '-NonInteractive', '-Command',
      "if ($PSVersionTable.PSVersion.ToString(2) -ne '5.1') { exit 91 }; " +
      '& npx.cmd ' + flags.join(' ') + ' $env:LC_NPX_URL ' + args.join(' ') + '; exit $LASTEXITCODE']];
  } else if (shell === 'CMD') {
    command = [env.ComSpec, ['/d', '/c', 'npx.cmd', ...flags, '%LC_NPX_URL%', ...args]];
  } else {
    const [exe, ...start] = shell === 'Bash' ? ['/bin/bash', '--noprofile', '--norc'] : ['/bin/zsh', '-f'];
    command = [exe, [...start, '-c', 'exec npx "$@"', '--', ...flags, env.LC_NPX_URL, ...args]];
  }
  // Keep the event loop available for the HTTPS server. Never echo npm logs.
  return new Promise(resolve => {
    execFile(...command, {cwd:env.HOME, env, windowsHide:true, timeout:60000},
      err => resolve(err ? err.code : 0));
  });
}

module.exports = async function localRelease(t, {root, pkg, env, version, target, execute}) {
  const prefix = '/lxqy1234/laicai-cli/releases/download/v' + version + '/';
  const channel = process.platform === 'linux' ? 'manifest-linux' : 'manifest';
  assert.equal(target.manifest, channel);
  const manifest = channel + '.json', sig = channel + '.sig';
  const tarball = 'laicai-install.tgz';
  const files = new Map();
  let fault, violation = false;
  const seen = [];
  const server = https.createServer(certificate(root, env), (req, res) => {
    const file = req.url.startsWith(prefix) ? req.url.slice(prefix.length) : '';
    const privateHeader = Object.keys(req.headers).some(k => /^(?:authorization$|proxy-authorization$|cookie$|referer$|x-api-key$|x-bi-|x-laicai-|x-suda-)/.test(k));
    if (privateHeader || req.socket.remoteAddress !== '127.0.0.1' || req.method !== 'GET' || !files.has(file)) {
      violation = true;
      res.writeHead(404).end();
      return;
    }
    seen.push(file);
    if (fault === 'service' && file === manifest) return res.writeHead(503).end();
    let data = files.get(file);
    if (fault === 'signature' && file === sig) {
      const invalid = Buffer.from(data.toString(), 'base64url');
      invalid[0] ^= 1;
      data = Buffer.from(invalid.toString('base64url'));
    }
    if (fault === 'program' && file.startsWith('laicai-cli-')) {
      data = Buffer.from(data);
      data[0] ^= 1; // same length, different digest
    }
    res.writeHead(200, {'Content-Length':data.length, 'Content-Type':'application/octet-stream', 'Cache-Control':'no-store'}).end(data);
  });
  let connections = 0;
  server.on('connection', () => { connections++; });
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  t.after(() => new Promise(resolve => {
    server.close(resolve);
    server.closeAllConnections();
  }));
  const origin = 'https://127.0.0.1:' + server.address().port;
  const script = path.join(pkg, 'install.cjs');
  const source = fs.readFileSync(script, 'utf8');
  const marker = "const root = 'https://github.com/' + repository";
  assert.equal(source.split(marker).length, 2, 'installer root changed; review the local fixture');
  fs.writeFileSync(script, source.replace(marker, 'const root = ' + JSON.stringify(origin + '/') + ' + repository'));

  return async ({archive, body, signature, name, bytes}) => {
    files.set(tarball, archive);
    files.set(manifest, body);
    files.set(sig, Buffer.from(signature));
    files.set(name, bytes);
    for (const shell of shells) await t.test(shell + ' · npx HTTPS · ' + target.platform, async () => {
      const home = fs.mkdtempSync(path.join(root, '来菜 用户 '));
      const local = path.join(home, 'Local'), codex = path.join(home, '独立 Agent');
      fs.mkdirSync(local);
      const base = windows ? path.join(local, 'Laicai') : path.join(home, '.laicai');
      const command = windows ? 'laicai-cli.exe' : 'laicai-cli';
      const entry = windows ? path.join(base, 'bin', command) : path.join(home, '.local', 'bin', command);
      const record = path.join(base, 'state.json');
      const child = {...env, HOME:home, USERPROFILE:home, LOCALAPPDATA:local, APPDATA:path.join(home, 'Roaming'),
        CODEX_HOME:codex, XDG_CACHE_HOME:path.join(home, 'cache'), LC_NPX_URL:origin + prefix + tarball,
        npm_config_registry:origin + '/no-registry/', npm_config_globalconfig:path.join(root, 'empty-global.npmrc'),
        npm_config_offline:'false', npm_config_audit:'false', npm_config_fetch_retries:'0',
        npm_config_strict_ssl:'true', npm_config_fund:'false', npm_config_loglevel:'error'};
      const ca = path.join(root, 'local.crt');
      async function check(stage, expected) {
        fault = stage;
        seen.length = 0;
        const options = {...child, npm_config_cache:fs.mkdtempSync(path.join(root, 'cache-'))};
        if (stage !== 'untrusted') Object.assign(options, {NODE_EXTRA_CA_CERTS:ca, npm_config_cafile:ca});
        const prior = connections;
        const code = await launch(shell, options, stage === 'preview' || stage === 'untrusted');
        assert.ok(!violation, 'unexpected route, registry request or credential header');
        if (stage === 'untrusted') {
          assert.ok(Number.isInteger(code) && code !== 0 && connections > prior && !seen.length,
            'expected a connection attempt followed by TLS rejection before HTTP');
          return;
        }
        assert.equal(code, expected, shell + ' npx ' + stage);
        const required = [tarball, manifest];
        if (stage !== 'service') required.push(sig);
        if (stage !== 'service' && stage !== 'signature') required.push(name);
        assert.deepEqual([...new Set(seen)].sort(), required.sort());
        assert.equal(seen.filter(f => f === manifest).length, stage === 'service' ? 2 : 1);
      }
      const cli = args => JSON.parse(execute(entry, args, home, {...child, PATH:''}));
      await check('untrusted');
      await check('preview', 0);
      assert.ok(!fs.existsSync(base) && !fs.existsSync(entry) && !fs.existsSync(codex), 'preview installed files');
      await check('install', 0);
      assert.equal(cli(['doctor']).cliVersion, version);
      assert.deepEqual(cli(['skills', 'list', '--agent', 'codex']).targets[0].existing.sort(), ['laicai-operations','laicai-shared']);
      await check('repeat', 0);
      const before = fs.readFileSync(record);
      for (const [mode, exit] of [['signature',1], ['program',1], ['service',6]]) {
        await check(mode, exit);
        assert.ok(before.equals(fs.readFileSync(record)) && !fs.existsSync(path.join(base, 'transaction.json')), 'failed install changed active state');
        for (const file of [entry, path.join(base, 'versions', version, command)]) {
          assert.ok(bytes.equals(fs.readFileSync(file)), 'failed install changed the program');
        }
        assert.equal(cli(['doctor']).cliVersion, version);
      }
    });
  };
};
