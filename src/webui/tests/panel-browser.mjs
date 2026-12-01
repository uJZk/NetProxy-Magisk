// 验证面板入口的异步读取、独立错误状态及重试；需要 Playwright 和 Chromium。
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { spawn } from 'node:child_process';
import { createServer } from 'node:net';
import { existsSync } from 'node:fs';
import { setTimeout as delay } from 'node:timers/promises';

const require = createRequire(import.meta.url);
const { chromium } = require('playwright');
const serverSocket = createServer();
await new Promise((resolve, reject) => serverSocket.once('error', reject).listen(0, '127.0.0.1', resolve));
const { port } = serverSocket.address();
await new Promise(resolve => serverSocket.close(resolve));

function mockBridge(options) {
  const state = window.__panelMock = { pending: [], response: options.response };
  const encode = text => btoa(Array.from(new TextEncoder().encode(text), byte => String.fromCharCode(byte)).join(''));
  const reply = (callback, data, ok = true) => {
    const out = JSON.stringify({ schema: 1, ok, code: ok ? 'test.ok' : 'test.failed', message: ok ? 'ok' : '读取失败', data });
    window[callback](ok ? 0 : 1, `NETPROXY_BRIDGE_V1\nOUT:${encode(out)}\nERR:\n`, '');
  };
  state.release = (index, url) => { const callback = state.pending[index]; state.pending[index] = null; reply(callback, { url }); };
  window.ksu = { exec(command, _options, callback) {
    if (command.includes("'config' 'raw' 'panel'")) {
      if (state.response === 'hold') { state.pending.push(callback); return; }
      if (state.response === 'fail') { setTimeout(() => reply(callback, null, false), 0); return; }
      setTimeout(() => reply(callback, { url: state.response }), 0); return;
    }
    if (command.includes("'service' 'status'")) { setTimeout(() => reply(callback, { pid: 123 }, !options.failService), 0); return; }
    if (command.includes("'config' 'raw' 'show'")) { setTimeout(() => reply(callback, { url: '', interval: 0 }), 0); return; }
    if (command.includes("'config' 'read' 'module/auto_start'")) { setTimeout(() => reply(callback, { content: '{"auto_start":false}', revision: 'r1' }), 0); return; }
    if (command.includes("'core' 'status'")) { setTimeout(() => reply(callback, { active_channel: 'stable' }), 0); return; }
    throw Error(`未模拟的命令: ${command}`);
  } };
}

const server = spawn(process.execPath, ['node_modules/vite/bin/vite.js', '--host', '127.0.0.1', '--port', String(port), '--strictPort'], {
  cwd: new URL('..', import.meta.url), stdio: ['ignore', 'pipe', 'pipe'],
});
let browser;
try {
  const url = `http://127.0.0.1:${port}/`;
  for (let attempt = 0; attempt < 100; attempt++) {
    if (server.exitCode !== null) throw Error('Vite 启动失败');
    try { if ((await fetch(url)).ok) break; } catch { /* 等待监听 */ }
    if (attempt === 99) throw Error('Vite 启动超时');
    await delay(100);
  }
  const executablePath = process.env.CHROMIUM_PATH || (existsSync('/usr/bin/chromium') ? '/usr/bin/chromium' : undefined);
  browser = await chromium.launch({ executablePath, headless: true, args: ['--no-sandbox'] });
  async function open(options) {
    const page = await browser.newPage({ viewport: { width: 375, height: 812 } });
    page.setDefaultTimeout(7000);
    await page.addInitScript(mockBridge, options);
    await page.goto(url);
    return page;
  }
  // 其他初始化命令失败时，面板读取仍可完成；读取前避免误报“未配置”。
  let page = await open({ response: 'hold', failService: true });
  await page.getByText('正在读取面板地址…').waitFor();
  assert.equal(await page.getByRole('button', { name: 'sing-box 面板' }).isDisabled(), true);
  await page.waitForFunction(() => window.__panelMock.pending.length === 1);
  await page.evaluate(() => window.__panelMock.release(0, 'http://127.0.0.1:9090/ui/'));
  await page.waitForFunction(() => [...document.querySelectorAll('button')].some(button => button.textContent.includes('sing-box 面板') && !button.disabled));
  assert.equal(await page.getByText('配置中没有可用的面板地址').count(), 0);
  await page.close();
  // 页面刷新重叠时，旧请求不能覆盖新请求的地址。
  page = await open({ response: 'hold' });
  await page.waitForFunction(() => window.__panelMock.pending.length === 1);
  await page.getByRole('button', { name: 'sing-box 配置' }).click();
  await page.getByRole('button', { name: /返回/ }).click();
  await page.waitForFunction(() => window.__panelMock.pending.length === 2);
  await page.evaluate(() => window.__panelMock.release(1, 'http://127.0.0.1:9090/ui/'));
  await page.waitForFunction(() => [...document.querySelectorAll('button')].some(button => button.textContent.includes('sing-box 面板') && !button.disabled));
  await page.evaluate(() => window.__panelMock.release(0, ''));
  await page.waitForTimeout(100);
  assert.equal(await page.getByRole('button', { name: 'sing-box 面板' }).isEnabled(), true);
  await page.close();
  // 真正没有地址时保留入口并解释原因。
  page = await open({ response: '' });
  await page.getByText('配置中没有可用的面板地址').waitFor();
  assert.equal(await page.getByRole('button', { name: 'sing-box 面板' }).isDisabled(), true);
  await page.close();
  // 读取失败不误报未配置，可单独重试。
  page = await open({ response: 'fail' });
  await page.getByText('读取面板地址失败：读取失败').waitFor();
  assert.equal(await page.getByRole('button', { name: 'sing-box 面板' }).isDisabled(), true);
  await page.evaluate(() => { window.__panelMock.response = 'http://127.0.0.1:9090/ui/'; });
  await page.getByRole('button', { name: '重试读取面板地址' }).click();
  await page.waitForFunction(() => [...document.querySelectorAll('button')].some(button => button.textContent.includes('sing-box 面板') && !button.disabled));
  assert.equal(await page.getByText('读取面板地址失败：读取失败').count(), 0);
  await page.close();
  console.log('面板入口异步加载、失败独立恢复和未配置状态测试通过');
} finally {
  await browser?.close();
  server.kill();
}
