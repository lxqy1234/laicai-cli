#!/usr/bin/env node
'use strict';

// No runtime dependencies, install scripts, arbitrary endpoints or BI credentials.
const { createHash, createPublicKey, verify } = require('node:crypto');
const fs = require('node:fs');
const https = require('node:https');
const os = require('node:os');
const path = require('node:path');
const { spawnSync } = require('node:child_process');
const { createInterface } = require('node:readline/promises');
const { version, laicaiPlatforms: platforms } = require('./package.json');

const repository = 'lxqy1234/laicai-cli';
const root = 'https://github.com/' + repository + '/releases/download/v' + version + '/';
const maxProgram = 256 * 1024 * 1024;
const help = '选项：--agent workbuddy|codex|workbuddy,codex，--cli-only，--dry-run，--migrate，--login。\n--cli-only 不新增 Agent 助手；已受管的 Skill 仍随程序更新或修复。\n中断后仅用 --recover 恢复上次事务，不继续安装。\n默认优先接入已检测到的 WorkBuddy，其次是 Codex。不会自动迁移旧版、发起登录或修改 PATH。';
const unavailable = '该版本尚未开放此平台，请先使用经营 BI 网页。可在 GitHub Releases 查看支持的平台。';

class InstallError extends Error {
  constructor(message, exit = 1) {
    super(message);
    this.exit = exit;
  }
}

function options(args) {
  if (args.length === 1 && args[0] === '--recover') return {recover: true};
  const out = {};
  const seen = new Set();
  for (let i = 0; i < args.length; i++) {
    const flag = args[i];
    if (seen.has(flag)) throw new InstallError(help, 2);
    seen.add(flag);
    if (flag === '--agent') {
      const a = args[++i];
      if (!['workbuddy', 'codex', 'workbuddy,codex', 'codex,workbuddy'].includes(a)) throw new InstallError(help, 2);
      out.agent = a;
    } else if (['--cli-only', '--migrate', '--dry-run', '--login'].includes(flag)) {
      out[flag.slice(2)] = true;
    } else {
      throw new InstallError(help, 2);
    }
  }
  if ((out['cli-only'] && (out.agent || out.migrate)) || (out.login && out['dry-run'])) throw new InstallError(help, 2);
  return out;
}

function targetFor(system, arch, machine) {
  // An x64 Node process emulated on ARM is not a native x64 installation.
  if (arch === 'x64' && /^(?:aarch64|arm64)$/i.test(machine)) return;
  return platforms[system + '-' + arch];
}

function detect(home, codex) {
  for (const [name, folder] of [['workbuddy', path.join(home, '.workbuddy')], ['codex', codex || path.join(home, '.codex')]]) {
    if (path.isAbsolute(folder) && fs.lstatSync(folder, {throwIfNoEntry: false})?.isDirectory()) return name;
  }
  return '';
}

function allowedAsset(url) {
  return url.protocol === 'https:' && !url.username && !url.password && !url.hash &&
    ['release-assets.githubusercontent.com', 'objects.githubusercontent.com'].includes(url.host) &&
    /^\/github-production-release-asset\/1506727659\/[a-zA-Z0-9-]+$/.test(url.pathname);
}

function downloadAgent(env = process.env, node = process.versions.node) {
  if (env.NODE_TLS_REJECT_UNAUTHORIZED === '0' ||
      /^(false|0)$/i.test(env.npm_config_strict_ssl || env.NPM_CONFIG_STRICT_SSL || '')) {
    throw new InstallError('检测到已关闭证书校验。请恢复严格 HTTPS 校验并配置受信任的证书后重试。', 6);
  }
  const options = {keepAlive: true, rejectUnauthorized: true};
  const proxy = env.https_proxy || env.HTTPS_PROXY;
  if (!proxy) {
    // npm can use HTTP_PROXY for HTTPS. Node's HTTPS agent does not.
    if (env.http_proxy || env.HTTP_PROXY || env.npm_config_https_proxy || env.NPM_CONFIG_HTTPS_PROXY ||
        env.npm_config_proxy || env.NPM_CONFIG_PROXY) {
      throw new InstallError('仅检测到 npm 或 HTTP 代理。请按企业策略配置 HTTPS_PROXY 后重试，不会改为直连。', 6);
    }
    return new https.Agent(options);
  }
  // Older versions silently ignore proxyEnv, even when npm downloaded the
  // bootstrap package through a proxy. Never retry these requests directly.
  const [major, minor] = node.split('.').map(Number);
  if (!(major === 22 && minor >= 21 || major === 24 && minor >= 5 || major > 24)) {
    throw new InstallError('当前 Node.js 无法使用 HTTPS_PROXY。请升级到 22.21+（22.x）或 24.5 及以上，不会改为直连。', 6);
  }
  try {
    const url = new URL(proxy);
    if (['http:', 'https:'].includes(url.protocol) && url.hostname && url.pathname === '/' && !url.search && !url.hash) {
      const proxyEnv = {HTTPS_PROXY: proxy, NO_PROXY: env.no_proxy ?? env.NO_PROXY};
      return new https.Agent({...options, proxyEnv});
    }
  } catch {
    // URL and Agent errors can include proxy credentials.
  }
  throw new InstallError('无法使用 HTTPS_PROXY。请检查企业代理地址及端口，不要关闭证书校验。', 6);
}

function get(url, agent) {
  return new Promise((resolve, reject) => {
    // Some clients override Node defaults. Always verify the certificate.
    const req = https.get(url, {agent, rejectUnauthorized: true, signal: AbortSignal.timeout(120000),
      headers: { 'User-Agent': 'laicai-install', 'Accept-Encoding': 'identity' }}, resolve);
    req.on('error', reject);
  });
}

async function download(name, limit, agent, request = get) {
  for (let attempt = 0; attempt < 2; attempt++) {
    try {
      let url = new URL(root + name);
      for (let hop = 0; hop <= 3; hop++) {
        const res = await request(url, agent);
        if ([301, 302, 303, 307, 308].includes(res.statusCode)) {
          res.destroy();
          const next = new URL(res.headers.location || '', url);
          if (!allowedAsset(next)) throw new InstallError('已阻止非 GitHub Release 的跳转。');
          url = next;
          continue;
        }
        if (res.statusCode !== 200) {
          res.destroy();
          if (res.statusCode === 404 && name === 'manifest-linux.json') throw new InstallError(unavailable);
          if ([403, 410].includes(res.statusCode) || res.statusCode >= 500) break;
          throw new InstallError('GitHub 上没有可用的版本文件（HTTP ' + res.statusCode + '）。', 6);
        }
        if (Number(res.headers['content-length']) > limit) {
          res.destroy();
          throw new InstallError('下载大小超出限制。');
        }
        const chunks = [];
        let size = 0;
        for await (const chunk of res) {
          size += chunk.length;
          if (size > limit) throw new InstallError('下载大小超出限制。');
          chunks.push(chunk);
        }
        return Buffer.concat(chunks, size);
      }
    } catch (err) {
      if (err instanceof InstallError) throw err;
      // Never echo a signed redirect URL, proxy configuration or response.
    }
  }
  throw new InstallError('无法通过 HTTPS 下载 GitHub Release。请检查网络、受信任证书和 HTTPS_PROXY。使用代理时请用 Node.js 22.21+（22.x）或 24.5 及以上；不要关闭证书校验。', 6);
}

function shape(value, keys) {
  return value !== null && typeof value === 'object' && Object.keys(value).length === keys.length &&
    keys.every(key => Object.hasOwn(value, key));
}

function validFile(file) {
  return shape(file, ['size', 'sha256']) && Number.isSafeInteger(file.size) && file.size > 0 && file.size <= maxProgram &&
    typeof file.sha256 === 'string' && /^[0-9a-f]{64}$/.test(file.sha256);
}

const versionPattern = /^(?:0|[1-9]\d{0,5})(?:\.(?:0|[1-9]\d{0,5})){2}(?:-(?:dev|rc)\.(?:0|[1-9]\d{0,5}))?$/;

function verifiedManifest(raw, signature, publicPin, platform, now = Date.now()) {
  const invalid = new InstallError('版本签名、清单或有效期不正确，未执行安装。');
  const pin = publicPin.trim();
  const sig = signature.toString('utf8').trim();
  if (raw.length > 32768 || !/^[A-Za-z0-9_-]{43}$/.test(pin) || !/^[A-Za-z0-9_-]{86}$/.test(sig) ||
      Buffer.from(pin, 'base64url').toString('base64url') !== pin) throw invalid;
  const key = createPublicKey({format: 'jwk', key: {kty: 'OKP', crv: 'Ed25519', x: pin}});
  const bytes = Buffer.from(sig, 'base64url');
  if (bytes.toString('base64url') !== sig || !verify(null, raw, key, bytes)) throw invalid;
  let m;
  try { m = JSON.parse(new TextDecoder('utf-8', {fatal: true}).decode(raw)); } catch { throw invalid; }
  if (!shape(m, ['schema', 'repository', 'sequence', 'version', 'skillsVersion', 'protocol', 'commit', 'notes',
      'expiresAt', 'rollback', 'blockedVersions', 'bootstrap', 'artifacts']) ||
      m.schema !== 1 || m.repository !== repository || m.version !== version || m.protocol !== '1.4.0' ||
      !versionPattern.test(version) || !version.startsWith('2.') || version.includes('-dev.') ||
      typeof m.skillsVersion !== 'string' || !versionPattern.test(m.skillsVersion) ||
      typeof m.notes !== 'string' || !m.notes.trim() || Buffer.byteLength(m.notes) > 4096 || /\p{Cc}/u.test(m.notes) ||
      !Number.isInteger(m.sequence) || m.sequence < 1 || m.sequence > 2147483647 || m.rollback !== false ||
      typeof m.commit !== 'string' || !/^[a-f0-9]{40}(?:[a-f0-9]{24})?$/.test(m.commit) ||
      !Array.isArray(m.blockedVersions) || m.blockedVersions.includes(version) ||
      m.blockedVersions.some(v => typeof v !== 'string' || !v.startsWith('2.') || !versionPattern.test(v)) ||
      typeof m.expiresAt !== 'string' || !/^\d{4}-\d{2}-\d{2}T\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/.test(m.expiresAt) ||
      !(Date.parse(m.expiresAt) > now) || !Array.isArray(m.artifacts) || !validFile(m.bootstrap) ||
      !m.artifacts.length || m.artifacts.length > 3 ||
      m.artifacts.some(a => !shape(a, ['platform', 'program']) || !validFile(a.program)) ||
      new Set(m.artifacts.map(a => a.platform)).size !== m.artifacts.length) throw invalid;
  const channels = m.artifacts.map(a => Object.values(platforms).find(t => t.platform === a.platform)?.manifest);
  if (!channels[0] || channels.some(name => name !== channels[0])) throw invalid;
  const target = m.artifacts.find(a => a.platform === platform);
  if (!target) throw new InstallError(unavailable);
  return { manifest: m, program: target.program };
}

function checkProgram(data, program) {
  if (data.length !== program.size || createHash('sha256').update(data).digest('hex') !== program.sha256) {
    throw new InstallError('程序大小或摘要不符，未执行安装。');
  }
}

function invoke(exe, args, inherit = false) {
  const result = spawnSync(exe, args, {encoding: 'utf8', shell: false,
    stdio: inherit ? 'inherit' : ['ignore', 'pipe', 'pipe'], windowsHide: true});
  if (result.status !== 0) {
    if (!inherit && result.stderr) process.stderr.write(result.stderr);
    throw new InstallError(inherit ? '授权未完成，程序已安装。' : '来菜 CLI 未完成此步骤。', result.status || 1);
  }
  return inherit ? undefined : JSON.parse(result.stdout);
}

async function install(exe, selection, manifest, pin, run = invoke) {
  const bundle = run(exe, ['__laicai_package_v1']);
  if (bundle.releaseKey !== pin.trim() || !bundle.canLogin || bundle.protocol !== manifest.protocol ||
      bundle.version !== manifest.version || bundle.skillsVersion !== manifest.skillsVersion ||
      bundle.sequence !== manifest.sequence || bundle.environment !== 'online' ||
      bundle.platform !== targetFor(process.platform, process.arch, os.machine())?.platform) {
    throw new InstallError('程序版本、平台、环境或公钥与发布信息不符。');
  }
  if (selection.recover) {
    const result = run(exe, ['install', '--recover', '--yes']);
    if (result.status !== 'recovered') throw new InstallError('未能恢复上次安装，请保留备份并检查安装目录。');
    console.log('已恢复上次安装事务。未继续安装、未授权，请重新预检。');
    return;
  }
  const args = ['install'];
  const agent = selection['cli-only'] ? '' : selection.agent || detect(os.homedir(), process.env.CODEX_HOME);
  if (agent) args.push('--agent', agent);
  const preflight = run(exe, [...args, '--dry-run']);
  if (preflight.status === 'recovery') {
    const message = '发现未完成的安装。核对后请在原 npx 包地址后仅加 --recover 恢复，完成后重新预检。';
    if (!selection['dry-run']) throw new InstallError(message);
    console.log(message);
    return;
  }
  // A signed withdrawal or policy update can advance the installation
  // sequence without rebuilding the active binary. Go checks this very
  // executable against the recorded size and digest before returning preview.
  const retainPolicy = preflight.previous === manifest.version && Number.isInteger(preflight.sequence) &&
    preflight.sequence > manifest.sequence && preflight.sequence <= 2147483647;
  if (!preflight.ok || preflight.status !== 'preview' || preflight.version !== manifest.version ||
      preflight.skillsVersion !== manifest.skillsVersion || preflight.sequence !== manifest.sequence && !retainPolicy) {
    throw new InstallError('程序自检与发布清单不符。');
  }
  console.log('来菜 CLI ' + preflight.version + ' → ' + preflight.entry);
  if (retainPolicy) console.log('同版本安装，保留本机已确认的发布策略序号 ' + preflight.sequence + '。');
  console.log('Agent 助手：' + (preflight.hosts.join('、') || '仅安装 CLI'));
  if (selection['cli-only'] && preflight.hosts.length) {
    console.log('--cli-only 不新增 Agent 助手；以上已受管的 Skill 仍随程序更新或修复。');
  }
  if (preflight.legacy?.length) console.log('将备份并移出扫描目录：' + preflight.legacy.join('、') + '。不会读取旧凭据。');
  if (selection['dry-run']) {
    console.log('仅预览，未安装、未授权。');
    return;
  }
  if (preflight.legacy?.length && !selection.migrate) {
    if (!process.stdin.isTTY || !process.stdout.isTTY) {
      throw new InstallError('请确认迁移旧版后，在安装命令末尾加上 --migrate 再运行。');
    }
    const rl = createInterface({ input: process.stdin, output: process.stdout });
    try {
      const answer = await rl.question('确认备份并切换旧版？[y/N] ');
      if (!/^y(es)?$/i.test(answer.trim())) throw new InstallError('已取消，保留旧版。');
    } finally {
      rl.close();
    }
  }
  if (preflight.legacy?.length) args.push('--migrate');
  if (!(Date.parse(manifest.expiresAt) > Date.now())) throw new InstallError('确认期间版本清单已过期，请重试。');
  const done = run(exe, [...args, '--yes']);
  if (done.status !== 'installed' || !Number.isInteger(done.sequence) || done.sequence < preflight.sequence) {
    throw new InstallError('未确认安装完成，请重新执行 --dry-run 核对安装状态。');
  }
  const status = run(done.entry, ['doctor']);
  if (!status.ok || status.cliVersion !== manifest.version || status.skillsVersion !== manifest.skillsVersion ||
      status.protocolVersion !== manifest.protocol ||
      !status.releaseConfigured || !status.signerConfigured) throw new InstallError('安装后自检失败，请运行 laicai-cli doctor。');
  console.log('已安装并核验：CLI ' + status.cliVersion + ' · Skill ' + status.skillsVersion + ' · 协议 ' + status.protocolVersion);
  if (done.backup) console.log('旧版备份：' + done.backup);
  if (status.pathStatus !== 'current') console.log('如找不到命令，请使用上方完整路径或将该目录加入用户 PATH。');
  if (done.hosts.length) console.log('请新建 Agent 助手会话，确认已识别经营概览。');
  if (selection.login) {
    console.log('请按提示由本人核对飞书账号和配对号；激活新授权会替换该账号的旧授权。');
    run(done.entry, ['auth', 'login', '--format', 'table'], true);
  } else {
    console.log('未发起登录。真实查数前，请本人运行 laicai-cli auth login。');
  }
}

async function main(args) {
  if (args.length === 1 && ['-h','--help'].includes(args[0])) return console.log(help);
  const selection = options(args);
  const target = targetFor(process.platform, process.arch, os.machine());
  if (!target) throw new InstallError('暂不支持在此平台安装。请使用经营 BI 网页，不要复制其他设备的授权。');
  const {platform, manifest: channel} = target;
  const pin = fs.readFileSync(path.join(__dirname, 'release.pub'), 'utf8');
  const agent = downloadAgent();
  const temp = fs.mkdtempSync(path.join(os.tmpdir(), 'laicai-install-'));
  try {
    const raw = await download(channel + '.json', 32768, agent);
    const sig = await download(channel + '.sig', 128, agent);
    const {manifest, program} = verifiedManifest(raw, sig, pin, platform);
    const name = 'laicai-cli-' + platform + (process.platform === 'win32' ? '.exe' : '');
    const data = await download(name, program.size, agent);
    checkProgram(data, program);
    if (!(Date.parse(manifest.expiresAt) > Date.now())) throw new InstallError('版本清单已过期，请重新运行。');
    const exe = path.join(temp, name);
    fs.writeFileSync(exe, data, {mode: 0o700, flag: 'wx'});
    await install(exe, selection, manifest, pin);
  } finally {
    agent.destroy();
    fs.rmSync(temp, {recursive: true, force: true});
  }
}

module.exports = { options, detect, allowedAsset, download, verifiedManifest, checkProgram, install, targetFor, downloadAgent };
if (require.main === module) {
  main(process.argv.slice(2)).catch(err => {
    console.error(err instanceof InstallError ? err.message : '安装中止。请检查系统权限、版本文件及网络连接。');
    process.exitCode = err instanceof InstallError ? err.exit : 1;
  });
}
