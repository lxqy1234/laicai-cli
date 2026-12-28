'use strict';

const assert = require('node:assert/strict');
const { generateKeyPairSync, createHash, sign } = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { Readable } = require('node:stream');
const test = require('node:test');
const { version } = require('./package.json');
const { options, detect, allowedAsset, download, verifiedManifest, checkProgram, targetFor, install, downloadAgent } = require('./install.cjs');

const { publicKey, privateKey } = generateKeyPairSync('ed25519');
const pin = publicKey.export({format: 'jwk'}).x;
const data = Buffer.from('sample program');
const program = { size: data.length, sha256: createHash('sha256').update(data).digest('hex') };
function example() {
  return {
    schema: 1, repository: 'lxqy1234/laicai-cli', version, skillsVersion: '2.0.0', protocol: '1.4.0',
    sequence: 1, commit: '1'.repeat(40), notes: '测试说明', expiresAt: new Date(Date.now()+60000).toISOString(),
    rollback: false, blockedVersions: [], bootstrap: program, artifacts: [{ platform: 'darwin-arm64', program }],
  };
}
function signed(m) {
  const body = Buffer.from(JSON.stringify(m) + '\n');
  return [body, Buffer.from(sign(null,body,privateKey).toString('base64url') + '\n')];
}

test('only known options reach the executable; migration and login are explicit', () => {
  assert.deepEqual(options([]), {});
  assert.deepEqual(options(['--recover']), {recover:true});
  assert.deepEqual(options(['--agent','workbuddy','--migrate']), {agent:'workbuddy',migrate:true});
  for (const args of [['--recover','--login'],['--recover','--dry-run'],['--recover','--agent','codex'],
    ['--login','--dry-run'],['--agent','codex','--cli-only'],['--url','bad'],
    ['--agent','workbuddy;echo'],['--migrate','--migrate'],['--agent'],['--token','bad']]) {
    assert.throws(() => options(args));
  }
});

test('only a verified same-version reinstall can keep a higher local policy sequence', async t => {
  t.mock.method(console, 'log', () => {});
  const m = {...example(), sequence: 5};
  const bundle = {...m, releaseKey:pin, canLogin:true, environment:'online',
    platform:targetFor(process.platform,process.arch,os.machine())?.platform};
  const preflight = {ok:true, status:'preview', version, skillsVersion:m.skillsVersion, previous:version, sequence:6, hosts:['codex']};
  const preview = (patch, metadata = {}) => install('fixture', {'dry-run':true, 'cli-only':true}, m, pin, (_, args) => {
    if (args[0] === '__laicai_package_v1') return {...bundle, ...metadata};
    assert.deepEqual(args, ['install', '--dry-run']);
    return {...preflight, ...patch};
  });
  await preview({});
  await preview({sequence:5, previous:'2.0.0'});
  for (const patch of [{previous:'2.0.0'}, {previous:undefined}, {version:'2.0.0'}, {skillsVersion:'2.1.9'},
    {sequence:4}, {sequence:6.1}, {sequence:2147483648}, {sequence:'6'}]) {
    await assert.rejects(preview(patch), /程序自检/);
  }
  await assert.rejects(preview({}, {sequence:4}), /程序版本/);
});

test('proxy policy is checked before network I/O without disclosing settings or disabling TLS', () => {
  const proxy = 'http://fixture:demo-secret@proxy.invalid:8000';
  const stopped = err => err.exit === 6 && !/demo-secret|proxy\.invalid/.test(err.message);
  for (const name of ['HTTPS_PROXY', 'https_proxy']) {
    for (const node of ['18.17.0', '20.19.0', '22.20.9', '23.11.0', '24.4.9']) {
      assert.throws(() => downloadAgent({[name]:proxy}, node), err => stopped(err) && /22\.21/.test(err.message));
    }
    for (const node of ['22.21.0', '22.22.0', '24.5.0', '25.0.0']) {
      const agent = downloadAgent({[name]:proxy, NO_PROXY:'example.invalid'}, node);
      assert.equal(agent.options.rejectUnauthorized, true);
      assert.equal(agent.options.proxyEnv.NO_PROXY, 'example.invalid');
      agent.destroy();
    }
  }
  for (const name of ['npm_config_https_proxy', 'NPM_CONFIG_HTTPS_PROXY', 'npm_config_proxy', 'NPM_CONFIG_PROXY', 'HTTP_PROXY', 'http_proxy']) {
    assert.throws(() => downloadAgent({[name]:proxy}, '24.5.0'), err => stopped(err) && /HTTPS_PROXY/.test(err.message));
  }
  for (const env of [{HTTPS_PROXY:'socks://demo-secret@proxy.invalid'}, {HTTPS_PROXY:'demo-secret'},
    {NODE_TLS_REJECT_UNAUTHORIZED:'0'}, {npm_config_strict_ssl:'false'}, {NPM_CONFIG_STRICT_SSL:'false'}]) {
    assert.throws(() => downloadAgent(env, '24.5.0'), stopped);
  }
  const direct = downloadAgent({}, '18.17.0');
  assert.equal(direct.options.rejectUnauthorized, true);
  direct.destroy();
});

test('only native targets with their own signed artifact are installable', () => {
  for (const [system, arch, platform, manifest] of [
    ['darwin', 'arm64', 'darwin-arm64', 'manifest'],
    ['darwin', 'x64', 'darwin-amd64', 'manifest'],
    ['win32', 'x64', 'windows-amd64', 'manifest'],
    ['linux', 'x64', 'linux-amd64', 'manifest-linux'],
  ]) {
    assert.deepEqual(targetFor(system, arch), {platform, manifest});
    const m = {...example(), commit:'a'.repeat(64), artifacts:[{platform, program}]};
    assert.deepEqual(verifiedManifest(...signed(m),pin,platform).program,program);
  }
  for (const system of ['win32', 'linux']) {
    assert.equal(targetFor(system,'arm64'),undefined);
    assert.equal(targetFor(system,'ia32'),undefined);
  }
  assert.equal(targetFor('win32','x64','ARM64'),undefined);
  assert.equal(targetFor('linux','x64','aarch64'),undefined);
  const mix = example();
  mix.artifacts.push({platform:'linux-amd64',program});
  assert.throws(()=>verifiedManifest(...signed(mix),pin,'darwin-arm64'));
  assert.throws(()=>verifiedManifest(...signed(mix),pin,'linux-amd64'));
});

test('discover the actual host, prefer WorkBuddy, do not create missing directories', t => {
  const home = fs.mkdtempSync(path.join(os.tmpdir(),'来菜 CLI '));
  t.after(()=>fs.rmSync(home,{recursive:true,force:true}));
  assert.equal(detect(home),'');
  assert.deepEqual(fs.readdirSync(home),[]);
  fs.mkdirSync(path.join(home,'.codex'));
  assert.equal(detect(home),'codex');
  assert.equal(detect(home,path.join(home,'another')),'');
  fs.mkdirSync(path.join(home,'.workbuddy'));
  assert.equal(detect(home),'workbuddy');
});

test('the exact bytes, pinned public key, release, expiry, platform and program must all match', () => {
  const base = example();
  const [raw,sig] = signed(base);
  assert.deepEqual(verifiedManifest(raw,sig,pin,'darwin-arm64').program,program);
  const longID = signed({...base, commit:'a'.repeat(64)});
  assert.deepEqual(verifiedManifest(...longID,pin,'darwin-arm64').program,program);
  assert.throws(()=>verifiedManifest(raw.subarray(0,-1),sig,pin,'darwin-arm64'));
  assert.throws(()=>verifiedManifest(raw,sig,'A'.repeat(43),'darwin-arm64'));
  for (const platform of ['windows-amd64', 'darwin-amd64', 'linux-amd64', 'linux-arm64']) {
    assert.throws(()=>verifiedManifest(raw,sig,pin,platform),/该版本尚未开放/);
  }
  for (const patch of [
    {sequence:0}, {repository:'other/repo'}, {commit:'not a commit'}, {commit:'a'.repeat(48)}, {protocol:'1.0.0'}, {rollback:true},
    {notes:'\x1b[99m'}, {notes:''}, {notes:'x'.repeat(4097)}, {skillsVersion:'2.0.invalid'}, {blockedVersions:['1.3.2']},
    {unexpected:'field'}, {expiresAt:'2099'}, {artifacts:[null]}, {bootstrap:{...program,url:'https://example.invalid'}},
    {version:'2.9.0'}, {expiresAt:'2000-01-01T00:00:00Z'}, {blockedVersions:[version]}, {artifacts:[]},
    {artifacts:base.artifacts.concat(base.artifacts)}, {bootstrap:{...program,size:0}},
    {artifacts:[{platform:'darwin-arm64',program:{...program,size:1e9}}]},
  ]) assert.throws(()=>verifiedManifest(...signed({...base,...patch}),pin,'darwin-arm64'));
  checkProgram(data,program);
  assert.throws(()=>checkProgram(Buffer.alloc(data.length),program));
  assert.throws(()=>checkProgram(data.subarray(0,-1),program));
});

const cdn = 'https://release-assets.githubusercontent.com/github-production-release-asset/1506727659/aa-bb?temporary=1';
function response(statusCode,body='',location='') {
  return Object.assign(Readable.from([Buffer.from(body)]),{statusCode,headers:{location}});
}
test('follow only this repository’s asset redirect, never forward a signed URL on retry', async () => {
  for (const bad of ['http://127.0.0.1/', 'https://github.com.evil.invalid/file', cdn.replace('1506727659','0'),
    cdn.replace('https://','https://me@'), cdn+'#bad', cdn.replace('https:','http:')]) {
    assert.equal(allowedAsset(new URL(bad)),false);
  }
  const seen = [];
  const result = await download('manifest.json',32768,null, async url => {
    seen.push(url.href);
    return url.hostname === 'github.com' ? response(302,'',cdn) : seen.length===2 ? response(403) : response(200,'ok');
  });
  assert.equal(result.toString(),'ok');
  assert.equal(seen.length,4);
  assert.equal(seen[0],seen[2]);
  assert.equal(seen[0],'https://github.com/lxqy1234/laicai-cli/releases/download/v'+version+'/manifest.json');
});

test('network errors are bounded, sensitive URL fragments are not echoed, oversized bodies stop',async()=>{
  let calls = 0;
  await assert.rejects(download('manifest.sig',128,null,async()=>{calls++;throw Error('private ticket');}),
    err=>err.exit===6 && !err.message.includes('private ticket'));
  assert.equal(calls,2);
  await assert.rejects(download('manifest.sig',2,null,async()=>response(200,'abc')),/大小/);
  await assert.rejects(download('manifest.sig',128,null,async()=>response(302,'','https://example.invalid/')),/跳转/);
  await assert.rejects(download('manifest-linux.json',32768,null,async()=>response(404)),/该版本尚未开放/);
  await assert.rejects(download('manifest-linux.sig',128,null,async()=>response(404)),err=>err.exit===6);
  await assert.rejects(download('manifest-linux.json',32768,null,async()=>response(500)),err=>err.exit===6);
});
