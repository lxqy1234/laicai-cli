'use strict';

const assert = require('node:assert/strict');
const { generateKeyPairSync, createHash, sign } = require('node:crypto');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { Readable } = require('node:stream');
const test = require('node:test');
const { version } = require('./package.json');
const { options, detect, allowedAsset, download, verifiedManifest, checkProgram } = require('./install.cjs');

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
  assert.deepEqual(options(['--agent','workbuddy','--migrate']), {agent:'workbuddy',migrate:true});
  for (const args of [['--login','--dry-run'],['--agent','codex','--cli-only'],['--url','bad'],
    ['--agent','workbuddy;echo'],['--migrate','--migrate'],['--agent'],['--token','bad']]) {
    assert.throws(() => options(args));
  }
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
  assert.throws(()=>verifiedManifest(raw,sig,pin,'windows-amd64'),/该版本尚未开放/);
  for (const patch of [
    {sequence:0}, {repository:'other/repo'}, {commit:'not a commit'}, {commit:'a'.repeat(48)}, {protocol:'1.0.0'}, {rollback:true},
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
});
