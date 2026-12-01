// 手动执行：node tests/material-browser.mjs。需要本机安装 Playwright 和 Chromium。
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { spawn } from 'node:child_process';
import { createServer } from 'node:net';
import { existsSync, mkdirSync } from 'node:fs';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';

const require = createRequire(import.meta.url);
const { chromium } = require('playwright');

// 在各页面检查可见组件之间的间距和可操作控件的触摸尺寸。
async function checkLayout(page, name, screenshotDir) {
  for (const colorScheme of ['light', 'dark']) {
    await page.emulateMedia({ colorScheme });
    await page.waitForFunction(scheme => document.querySelector('.v-application')?.classList.contains(`v-theme--${scheme}`), colorScheme);
    for (const width of [320, 375, 768]) {
      await page.setViewportSize({ width, height: 812 });
      const layout = await page.locator('main').evaluate(main => {
        const panel = main.querySelector('.app-panel');
        const columns = [...(panel?.querySelectorAll('a2ui-column > section') || [])];
        const visible = element => {
          const box = element.getBoundingClientRect();
          const style = getComputedStyle(element);
          return box.width > 0 && box.height > 0 && style.display !== 'none' && style.visibility !== 'hidden';
        };
        const visibleColumns = columns.map(column => [...column.children].filter(visible));
        const gaps = visibleColumns.flatMap(children => children.slice(1).map((item, index) => {
          const previous = children[index];
          const previousBox = previous.getBoundingClientRect();
          const box = item.getBoundingClientRect();
          return {
            from: previous.textContent.trim().slice(0, 28),
            to: item.textContent.trim().slice(0, 28),
            gap: box.top - previousBox.bottom,
            // 说明文本与标题或开关之间可更紧密，其余组件保留更宽间距。
            minimum: item.matches('p') || previous.matches('h1,h2,h3,h4,h5') ? 8 : 12,
          };
        }));
        const buttons = [...main.querySelectorAll('button')].filter(visible).map(button => ({
          label: button.textContent.trim(), height: button.getBoundingClientRect().height,
        }));
        return { overflow: document.documentElement.scrollWidth > innerWidth, childCount: visibleColumns.reduce((count, children) => count + children.length, 0), gaps, buttons };
      });
      assert.equal(layout.overflow, false, `${name} ${colorScheme} ${width}px 页面发生水平溢出`);
      assert.ok(layout.childCount > 0, `${name} 页面没有可见内容`);
      for (const item of layout.gaps) {
        assert.ok(item.gap >= item.minimum - 0.5, `${name} ${colorScheme} ${width}px：${item.from} → ${item.to} 间距 ${item.gap}px`);
      }
      for (const button of layout.buttons) {
        assert.ok(button.height >= 47.5, `${name} ${colorScheme} ${width}px：${button.label} 触摸高度 ${button.height}px`);
      }
      if (screenshotDir) await page.screenshot({ path: join(screenshotDir, `${name}-${colorScheme}-${width}.png`), fullPage: true });
    }
  }
  await page.emulateMedia({ colorScheme: 'light' });
  await page.setViewportSize({ width: 375, height: 812 });
}

async function freePort() {
  const server = createServer();
  await new Promise((resolve, reject) => server.once('error', reject).listen(0, '127.0.0.1', resolve));
  const { port } = server.address();
  await new Promise(resolve => server.close(resolve));
  return port;
}

// 模拟管理器桥接，不执行设备命令；断言使用真实页面产生的命令和暂存内容。
function mockBridge() {
  const state = window.__mock = {
    calls: [], files: {}, saved: [], held: null, interval: 0, running: false, failMitmRead: false, failNextApply: false,
    holdNextApply: false, heldApply: null, activeChannel: 'stable', nextSwitchSuccess: false,
    site: { enabled: false, target_ip: '192.2.0.1', car_probe: false,
      certificate: '', private_key: '', routes: [] },
  };
  const encode = text => btoa(Array.from(new TextEncoder().encode(text), byte => String.fromCharCode(byte)).join(''));
  const reply = (callback, out, code = 0) => {
    window[callback](code, `NETPROXY_BRIDGE_V1\nOUT:${encode(out)}\nERR:\n`, '');
  };
  const result = (data, ok = true, message = 'ok') => JSON.stringify({
    schema: 1, ok, code: ok ? 'test.ok' : 'test.failed', message, data,
  });
  state.release = () => {
    const cb = state.held;
    state.held = null;
    reply(cb, result(null, false, '目标核心配置检查失败: unknown field'), 1);
  };
  state.releaseApply = () => {
    const held = state.heldApply;
    state.heldApply = null;
    state.site = held.site;
    state.saved.push(held.site);
    reply(held.callback, result({ revision: 'mitm-r1' }));
  };
  window.ksu = {
    exec(command, _options, callback) {
      state.calls.push(command);
      let out = '';
      if (command.includes("'core' 'switch'") && state.nextSwitchSuccess) {
        state.nextSwitchSuccess = false; state.activeChannel = 'testing';
        setTimeout(() => reply(callback, result({})), 0); return;
      }
      if (command.includes("'core' 'switch'") || command.includes("'core' 'update'")) { state.held = callback; return; }
      if (command.includes("'service' 'status'")) out = result({ pid: state.running ? 123 : 0 });
      else if (command.includes("'service' 'start'")) { state.running = true; out = result({}); }
      else if (command.includes("'service' 'stop'")) { state.running = false; out = result({}); }
      else if (command.includes("'config' 'raw' 'show'")) out = result({ url: 'https://example.test/config', interval: state.interval });
      else if (command.includes("'config' 'raw' 'set-interval'")) {
        state.interval = Number(command.match(/'set-interval' '(\d+)'/)?.[1]);
        out = result({});
      } else if (command.includes("'config' 'read' 'module/auto_start'")) {
        out = result({ content: '{"auto_start":false}', revision: 'module-r1', status: '{}' });
      } else if (command.includes("'config' 'raw' 'panel'")) out = result({ url: '' });
      else if (command.includes("'config' 'raw' 'clear-cache'")) out = result({});
      else if (command.includes("'core' 'status'")) out = result({ active: state.activeChannel === 'stable' ? '1.0' : '1.1-beta', stable: '1.0', testing: '1.1-beta', active_channel: state.activeChannel });
      else if (command.includes("'logs' 'show'")) out = result({ content: 'literal <img src=x onerror="window.__xss=1"> https://example.test/%22\n```\nend\n' + 'log line\n'.repeat(120) });
      else if (command.includes("'config' 'read' '--include-private' 'mitm'") || command.includes("'config' 'read' 'mitm'")) {
        if (state.failMitmRead) { setTimeout(() => reply(callback, result(null, false, '读取设置失败'), 1), 0); return; }
        out = result({ content: JSON.stringify(state.site), revision: 'mitm-r1', status: '{"state":"stopped","message":"后台已停止"}' });
      } else if (command.includes('mktemp /data/local/tmp/netproxy.XXXXXXXX')) {
        out = '/data/local/tmp/netproxy.abcdefgh\n';
        state.files['/data/local/tmp/netproxy.abcdefgh'] = '';
      } else if (command.includes('base64 -d >>')) {
        const encoded = command.match(/printf %s '([^']*)' \| base64 -d >> '([^']+)'/);
        if (!encoded) throw Error('暂存写入命令格式不匹配');
        state.files[encoded[2]] += new TextDecoder().decode(Uint8Array.from(atob(encoded[1]), ch => ch.charCodeAt(0)));
      } else if (command.includes("'config' 'apply'") && command.includes("'mitm'")) {
        const path = command.match(/'(\/data\/local\/tmp\/netproxy\.[^']+)'/)?.[1];
        if (state.failNextApply) { state.failNextApply = false; setTimeout(() => reply(callback, result(null, false, '测试保存失败'), 1), 0); return; }
        if (state.holdNextApply) { state.holdNextApply = false; state.heldApply = { callback, site: JSON.parse(state.files[path]) }; return; }
        state.site = JSON.parse(state.files[path]);
        state.saved.push(state.site);
        out = result({ revision: 'mitm-r1' });
      } else if (command.includes('rm -f ')) { /* 已读取的测试暂存文件 */ }
      else throw Error(`未模拟命令: ${command}`);
      setTimeout(() => reply(callback, out), 0);
    },
  };
}

let server;
let browser;
try {
  const port = await freePort();
  server = spawn(process.execPath, ['node_modules/vite/bin/vite.js', '--host', '127.0.0.1', '--port', String(port), '--strictPort'], {
    cwd: new URL('..', import.meta.url), stdio: ['ignore', 'pipe', 'pipe'],
  });
  const url = `http://127.0.0.1:${port}/`;
  for (let attempt = 0; attempt < 100; attempt++) {
    if (server.exitCode !== null) throw Error('Vite 启动失败');
    try { if ((await fetch(url)).ok) break; } catch { /* 等待服务监听 */ }
    if (attempt === 99) throw Error('Vite 启动超时');
    await delay(100);
  }
  const executablePath = process.env.CHROMIUM_PATH || (existsSync('/usr/bin/chromium') ? '/usr/bin/chromium' : undefined);
  browser = await chromium.launch({ executablePath, headless: true, args: ['--no-sandbox'] });
  const page = await browser.newPage({ viewport: { width: 375, height: 812 }, deviceScaleFactor: 1 });
  page.setDefaultTimeout(7000);
  const pageErrors = [];
  const requests = [];
  page.on('request', request => requests.push(request.url()));
  page.on('pageerror', error => pageErrors.push(error.message));
  page.on('console', message => {
    // 本地开发页没有 favicon，浏览器自动请求与 WebUI 功能无关。
    if (message.type() === 'error' && !message.location().url.endsWith('/favicon.ico')) {
      pageErrors.push(`${message.text()} (${message.location().url})`);
    }
  });
  await page.addInitScript(mockBridge);
  await page.goto(url);
  const screenshotDir = process.env.SCREENSHOT_DIR;
  if (screenshotDir) mkdirSync(screenshotDir, { recursive: true });
  await page.getByRole('button', { name: 'sing-box 配置' }).waitFor();
  await checkLayout(page, 'home', screenshotDir);
  await page.getByRole('button', { name: 'sing-box 配置' }).click();
  await page.getByText('当前版本 1.0').waitFor();

  await checkLayout(page, 'config', screenshotDir);
  await page.getByRole('button', { name: '清除下载缓存' }).click();
  const clearNotice = page.locator('[data-a2ui-id="clear-notice"]');
  await clearNotice.getByText('下载缓存已清除').waitFor();
  assert.equal(await clearNotice.evaluate(element => element.previousElementSibling?.textContent?.includes('清除下载缓存')), true);

  // 服务开关点击必须更新模型并发送启动命令。
  await page.getByText('服务', { exact: true }).click();
  await page.waitForFunction(() => window.__mock.running);
  assert.ok(await page.evaluate(() => window.__mock.calls.some(call => call.includes("'service' 'start'"))));
  await page.getByText('服务', { exact: true }).click();
  await page.waitForFunction(() => !window.__mock.running);

  // 时间间隔编辑经过 A2UI 模型并发出保存命令。
  const interval = page.getByLabel('更新间隔（秒，0 表示关闭自动更新）');
  await interval.fill('60');
  await page.waitForFunction(() => window.__mock.interval === 60);

  // 当其他操作进入忙碌状态时，已打开的选项列表必须关闭，不能继续改值。
  const channel = page.getByLabel('渠道');
  const field = channel.locator('xpath=ancestor::div[contains(concat(" ", normalize-space(@class), " "), " v-field ")][1]');
  await field.click();
  await page.getByRole('option', { name: '测试版' }).waitFor();
  // 模拟异步状态变化时触发的并发操作，覆盖已打开弹层的状态收敛。
  await page.getByRole('button', { name: '更新核心' }).evaluate(button => button.click());
  await page.waitForFunction(() => window.__mock.held !== null);
  await page.getByRole('option', { name: '测试版' }).waitFor({ state: 'hidden' });
  assert.equal(await channel.isDisabled(), true);
  assert.equal(await channel.inputValue(), '正式版');
  await page.evaluate(() => window.__mock.release());
  await page.getByRole('button', { name: '更新核心' }).waitFor({ state: 'visible' });
  await page.waitForFunction(() => !document.querySelector('fieldset')?.disabled);

  // 切换中的按钮必须真正禁用，失败回调后显示原因并恢复。
  await field.click();
  await page.getByRole('option', { name: '测试版' }).click();
  await page.getByRole('button', { name: '切换核心' }).click();
  await page.waitForFunction(() => window.__mock.held !== null);
  assert.equal(await page.getByRole('button', { name: '更新核心' }).isDisabled(), true);
  assert.equal(await page.locator('fieldset').locator('button, input, textarea').evaluateAll(elements => elements.every(element => element.matches(':disabled'))), true);
  await page.evaluate(() => window.__mock.release());
  await page.locator('[data-a2ui-id="switch-notice"]').getByText('目标核心配置检查失败: unknown field', { exact: false }).waitFor();
  assert.equal(await page.locator('[data-a2ui-id="switch-notice"]').evaluate(element => element.previousElementSibling?.textContent?.includes('切换核心')), true);
  assert.equal(await page.getByRole('button', { name: '更新核心' }).isEnabled(), true);
  await page.evaluate(() => { window.__mock.nextSwitchSuccess = true; });
  await page.getByRole('button', { name: '切换核心' }).click();
  await page.locator('[data-a2ui-id="switch-notice"]').getByText('核心已切换').waitFor();
  assert.equal(await page.getByRole('button', { name: '切换核心' }).isDisabled(), true);
  assert.equal(await page.locator('[data-a2ui-id="switch-notice"]').evaluate(element => element.previousElementSibling?.textContent?.includes('切换核心')), true);

  await page.getByRole('button', { name: /返回/ }).click();
  await page.getByRole('button', { name: '日志' }).click();
  try { await page.getByText('literal <img src=x onerror="window.__xss=1">', { exact: false }).waitFor(); }
  catch (error) {
    console.error('日志页面文本:', await page.locator('body').innerText());
    console.error('日志页面 HTML:', await page.locator('.logs-page').innerHTML());
    console.error('页面错误:', pageErrors);
    throw error;
  }
  assert.equal(await page.locator('img[src="x"]').count(), 0);
  assert.equal(await page.locator('.logs-page a').count(), 0);
  assert.equal(await page.evaluate(() => window.__xss), undefined);
  assert.equal(requests.some(request => new URL(request).pathname === '/x'), false, '日志触发了图片请求');
  const logBlock = page.locator('.logs-page pre');
  assert.equal(await logBlock.evaluate(element => element.scrollHeight > element.clientHeight && getComputedStyle(element).overflowY === 'auto'), true);
  await checkLayout(page, 'logs', screenshotDir);
  // 日志框外的页面与日志框本身都能独立滚动。
  await page.setViewportSize({ width: 320, height: 568 });
  await page.evaluate(() => window.scrollTo(0, 0));
  await page.mouse.move(4, 400);
  await page.mouse.wheel(0, 400);
  await page.waitForFunction(() => window.scrollY > 0);
  await logBlock.scrollIntoViewIfNeeded();
  await logBlock.evaluate(element => { element.scrollTop = 0; });
  const logBox = await logBlock.boundingBox();
  assert.ok(logBox);
  await page.mouse.move(logBox.x + logBox.width / 2, logBox.y + logBox.height / 2);
  await page.mouse.wheel(0, 300);
  await page.waitForFunction(() => document.querySelector('.logs-page pre')?.scrollTop > 0);

  await page.getByRole('button', { name: /返回/ }).click();
  await page.getByRole('button', { name: 'MITM', exact: true }).click();
  const target = page.getByLabel('目标 IPv4');
  await target.waitFor();
  await checkLayout(page, 'mitm', screenshotDir);
  assert.equal(await page.getByRole('checkbox', { name: '服务' }).count(), 1);
  assert.equal(await page.getByText('服务已停止', { exact: true }).count(), 1);
  assert.equal(await page.getByText('基本设置', { exact: true }).count(), 0);
  await page.getByRole('checkbox', { name: '强制检测为联网' }).check();
  await page.waitForFunction(() => window.__mock.saved.some(site => site.car_probe === true));
  assert.equal(await page.getByText('恢复语音').count(), 0);
  assert.equal(await page.getByText('联网检测应答').count(), 0);
  assert.equal(await page.getByText('connman.vn.cloud.tesla.cn', { exact: false }).count(), 0);
  await page.evaluate(() => { window.__mock.failNextApply = true; });
  await target.fill('192.2.0.6');
  const targetFeedback = page.locator('[data-a2ui-id="target-feedback"]');
  await targetFeedback.getByText('测试保存失败', { exact: false }).waitFor();
  assert.equal(await targetFeedback.evaluate(element => element.previousElementSibling?.querySelector('input') !== null), true);
  // 再编辑其他字段，整份草稿保存成功后，旧字段的失败提示应消失。
  await page.getByRole('checkbox', { name: '强制检测为联网' }).uncheck();
  await page.waitForFunction(() => window.__mock.saved.some(site => site.target_ip === '192.2.0.6' && site.car_probe === false));
  await targetFeedback.waitFor({ state: 'hidden' });
  await target.fill('192.2.0.7');
  await page.waitForFunction(() => window.__mock.saved.some(site => site.target_ip === '192.2.0.7'));
  await page.getByRole('button', { name: '添加接口' }).click();
  await page.getByLabel('路径', { exact: true }).fill('/health');
  await page.getByLabel('JSON 响应').fill('{');
  const invalidJson = page.locator('[data-a2ui-id="route-0-body-feedback"]');
  await invalidJson.getByText('请补全接口的 JSON 响应', { exact: false }).waitFor();
  assert.equal(await invalidJson.evaluate(element => element.previousElementSibling?.querySelector('textarea') !== null), true);
  await page.getByLabel('JSON 响应').fill('{"ok":true}');
  await page.waitForFunction(() => window.__mock.saved.some(site => site.routes.some(route => route.path === '/health' && route.json.ok === true)));
  await invalidJson.waitFor({ state: 'hidden' });
  // 删除失败时保留原接口，错误位于该接口的删除按钮下方；重试成功才移除。
  await page.evaluate(() => { window.__mock.failNextApply = true; });
  await page.getByRole('button', { name: '删除接口' }).click();
  const deleteFeedback = page.locator('[data-a2ui-id="route-0-delete-feedback"]');
  await deleteFeedback.getByText('测试保存失败', { exact: false }).waitFor();
  assert.equal(await deleteFeedback.evaluate(element => element.previousElementSibling?.textContent?.includes('删除接口')), true);
  assert.equal(await page.getByLabel('路径', { exact: true }).inputValue(), '/health');
  await page.getByRole('button', { name: '删除接口' }).click();
  await page.waitForFunction(() => window.__mock.site.routes.length === 0);
  await page.getByRole('button', { name: '删除接口' }).waitFor({ state: 'hidden' });
  assert.equal(await page.evaluate(() => window.__mock.site.routes.length), 0);
  const backup = { format: 'netproxy-mitm', version: 1, mitm: {
    enabled: false, target_ip: '192.2.0.8', car_probe: false,
    voice_restore: true, voice_upstream: '203.0.113.5', certificate: '', private_key: '', routes: [],
  } };
  await page.locator('.mitm-settings input[type=file]').setInputFiles({
    name: 'backup.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(backup)),
  });
  await page.waitForFunction(() => window.__mock.saved.some(site => site.target_ip === '192.2.0.8'));
  await page.waitForFunction(() => [...document.querySelectorAll('.mitm-settings input')].some(input => input.value === '192.2.0.8'));
  assert.equal(await target.inputValue(), '192.2.0.8');
  assert.equal(await page.evaluate(() => {
    const imported = window.__mock.saved.find(site => site.target_ip === '192.2.0.8');
    return Object.hasOwn(imported, 'voice_restore') || Object.hasOwn(imported, 'voice_upstream');
  }), false);

  // 删除操作跨页面完成时继续保存，不得重建已卸载页面或报错。
  await page.getByRole('button', { name: '添加接口' }).click();
  await page.getByLabel('路径', { exact: true }).fill('/later');
  await page.waitForFunction(() => window.__mock.site.routes.some(route => route.path === '/later'));
  await page.evaluate(() => { window.__mock.holdNextApply = true; });
  await page.getByRole('button', { name: '删除接口' }).click();
  await page.waitForFunction(() => window.__mock.heldApply !== null);
  assert.equal(await page.getByRole('button', { name: '删除接口' }).isDisabled(), true);
  await page.getByRole('button', { name: /返回/ }).click();
  await page.evaluate(() => window.__mock.releaseApply());
  await page.waitForFunction(() => window.__mock.site.routes.length === 0);
  await page.getByRole('button', { name: 'MITM', exact: true }).click();
  await page.getByLabel('目标 IPv4').waitFor();

  // PEM 字段在窄屏下随视口收缩，超出高度后在各自输入框内滚动。
  await page.setViewportSize({ width: 320, height: 568 });
  const pem = Array.from({ length: 100 }, (_, index) => `line-${index}`).join('\n');
  for (const label of ['证书链（PEM）', '私钥（PEM）']) {
    const input = page.getByLabel(label);
    await input.fill(pem);
    await page.waitForFunction(element => element.scrollHeight > element.clientHeight, await input.elementHandle());
    const dimensions = await input.evaluate(element => ({
      height: element.getBoundingClientRect().height,
      boxHeight: element.closest('.v-field').getBoundingClientRect().height,
      max: window.innerHeight * 0.4,
      overflow: getComputedStyle(element).overflowY,
    }));
    assert.ok(dimensions.height <= dimensions.max + 2 && dimensions.boxHeight <= dimensions.max + 2, `${label} 高度超过视口的五分之二`);
    assert.match(dimensions.overflow, /auto|scroll/);
    await input.evaluate(element => { element.scrollTop = element.scrollHeight; });
    assert.ok(await input.evaluate(element => element.scrollTop) > 0, `${label} 无法在框内滚动`);
  }

  // JSON 响应单独限制为视口高度的三分之二，视口变化时更新上限。
  await page.getByRole('button', { name: '添加接口' }).click();
  const response = page.getByLabel('JSON 响应');
  await response.fill(JSON.stringify({ lines: Array.from({ length: 100 }, (_, index) => `line-${index}`) }, null, 2));
  for (const height of [568, 420]) {
    await page.setViewportSize({ width: 320, height });
    await page.waitForFunction(element => element.scrollHeight > element.clientHeight, await response.elementHandle());
    const dimensions = await response.evaluate(element => ({
      height: element.getBoundingClientRect().height,
      boxHeight: element.closest('.v-field').getBoundingClientRect().height,
      max: window.innerHeight * 2 / 3,
      overflow: getComputedStyle(element).overflowY,
    }));
    assert.ok(dimensions.height <= dimensions.max + 2 && dimensions.boxHeight <= dimensions.max + 2, 'JSON 响应高度超过视口的三分之二');
    assert.match(dimensions.overflow, /auto|scroll/);
    await response.evaluate(element => { element.scrollTop = element.scrollHeight; });
    assert.ok(await response.evaluate(element => element.scrollTop) > 0, 'JSON 响应无法在框内滚动');
    if (screenshotDir && height === 568) {
      await response.scrollIntoViewIfNeeded();
      await page.screenshot({ path: join(screenshotDir, 'mitm-json-response-320.png') });
    }
  }

  // 页面读取错误应显示在页眉之前，恢复后仍能重试。
  await page.evaluate(() => { window.__mock.failMitmRead = true; });
  await page.getByRole('button', { name: /返回/ }).click();
  await page.getByRole('button', { name: 'MITM', exact: true }).click();
  const pageNotice = page.locator('.app-content > .app-notice');
  await pageNotice.getByText('读取设置失败', { exact: false }).waitFor();
  assert.equal(await pageNotice.evaluate(element => element.nextElementSibling?.tagName), 'HEADER');
  await page.evaluate(() => { window.__mock.failMitmRead = false; });
  await page.getByRole('button', { name: '重试读取设置' }).click();
  await page.getByLabel('目标 IPv4').waitFor();

  for (const width of [320, 375]) {
    await page.setViewportSize({ width, height: 812 });
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), true, `${width}px 页面发生水平溢出`);
  }
  assert.deepEqual(pageErrors, [], '页面出现 JavaScript 异常或控制台错误');
  console.log('Material + A2UI 移动端交互、忙碌状态、日志和 MITM 测试通过');
} finally {
  if (browser) await browser.close();
  if (server) server.kill('SIGTERM');
}
