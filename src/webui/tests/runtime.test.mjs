import { test } from "node:test";
import assert from "node:assert/strict";
import {
  mkdtempSync,
  mkdirSync,
  writeFileSync,
  rmSync,
  readFileSync,
  readdirSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { spawnSync } from "node:child_process";
import { checkBuild } from "../scripts/check-build.mjs";
import { decodeCtlResult } from "../src/contract.ts";
import { bridgeShell, decodeBridgeResult } from "../src/bridge-transport.ts";

test("核心切换通过安全桥接保留失败输出和退出码", t => {
  const dir = mkdtempSync(join(tmpdir(), "netproxy-core-test-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const message = '配置不兼容: https://example.test/a%22b%0Ac\n下一行';
  const payload = JSON.stringify({ schema: 1, ok: false, code: "command.failed", message });
  const script = join(dir, "core");
  writeFileSync(script, `#!/bin/sh\nprintf '%s' '${payload}'\nprintf '诊断: %%22\\n' >&2\nexit 7\n`, { mode: 0o700 });
  const result = spawnSync("sh", ["-c", bridgeShell(`'${script}'`, join(dir, "tmp.XXXXXXXX"))], { encoding: "utf8" });
  assert.equal(result.status, 7);
  assert.equal(result.stderr, "");
  assert.doesNotMatch(result.stdout, /%/);
  const decoded = decodeBridgeResult({ out: result.stdout, err: result.stderr, code: result.status });
  assert.equal(decoded.out, payload);
  assert.equal(decoded.err, "诊断: %22\n");
  assert.equal(decoded.code, 7);
  assert.equal(decodeCtlResult(decoded).message, message);
  assert.deepEqual(readdirSync(dir), ["core"]);
});

test("KernelSU 外层 shell 能继续读取桥接命令的成功和失败状态", t => {
  const dir = mkdtempSync(join(tmpdir(), "netproxy-libsu-test-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  for (const code of [0, 7]) {
    const payload = JSON.stringify({ schema: 1, ok: code === 0, code: "test.result", message: "测试结果" });
    const command = `printf '%s' '${payload}'; exit ${code}`;
    // 模拟 libsu 在用户命令之后追加结束标记和前一条命令的退出码。
    const input = `${bridgeShell(command, join(dir, "tmp.XXXXXXXX"))}\nprintf 'LIBSU_RESULT:%s\\n' "$?"\n`;
    const result = spawnSync("sh", [], { input, encoding: "utf8" });
    assert.equal(result.status, 0);
    assert.equal(result.stderr, "");
    const match = result.stdout.match(/\nLIBSU_RESULT:(\d+)\n$/);
    assert.ok(match, "桥接结束后外层 shell 应继续执行");
    assert.equal(Number(match[1]), code);
    const decoded = decodeBridgeResult({ out: result.stdout.slice(0, match.index + 1), err: "", code: Number(match[1]) });
    assert.equal(decoded.out, payload);
    assert.equal(decodeCtlResult(decoded).ok, code === 0);
  }
  assert.deepEqual(readdirSync(dir), []);
});

test("命令传输中断时提示结果未知且不伪报成功", () => {
  for (const out of ["", "NETPROXY_BRIDGE_V1\nOUT:////\nERR:*", "NETPROXY_BRIDGE_V1\nOUT:QQ=="]) {
    const result = decodeBridgeResult({ out, err: "", code: 0 });
    assert.notEqual(result.code, 0);
    assert.match(result.err, /无法确认操作结果/);
  }
});

test("普通 shell 命令的 exit 与百分号输出不破坏桥接", t => {
  const dir = mkdtempSync(join(tmpdir(), "netproxy-bridge-test-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const command = "printf '%s' '日志含 %22 和 %0A'; printf '%s' '错误 %0A' >&2; exit 4";
  const result = spawnSync("sh", ["-c", bridgeShell(command, join(dir, "tmp.XXXXXXXX"))], { encoding: "utf8" });
  assert.equal(result.stderr, "");
  assert.doesNotMatch(result.stdout, /%/);
  assert.deepEqual(decodeBridgeResult({ out: result.stdout, err: result.stderr, code: result.status }), {
    out: "日志含 %22 和 %0A", err: "错误 %0A", code: 4,
  });
  assert.deepEqual(readdirSync(dir), []);
});

test("桥接可以还原包含百分号的 2 MiB 日志", t => {
  const dir = mkdtempSync(join(tmpdir(), "netproxy-bridge-log-test-"));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const command = "yes 'entry %22' | head -c 2097152";
  const result = spawnSync("sh", ["-c", bridgeShell(command, join(dir, "tmp.XXXXXXXX"))], {
    encoding: "utf8", maxBuffer: 4 * 1024 * 1024,
  });
  assert.equal(result.status, 0);
  const decoded = decodeBridgeResult({ out: result.stdout, err: result.stderr, code: result.status });
  assert.equal(new TextEncoder().encode(decoded.out).length, 2097152);
  assert.ok(decoded.out.includes("entry %22"));
  assert.equal(decoded.err, "");
});
test('构建产物引用本地非空资源', t=>{
 const dir=mkdtempSync(join(tmpdir(),'netproxy-web-'))
 t.after(()=>rmSync(dir,{recursive:true,force:true}))
 writeFileSync(join(dir,'index.html'),'<script src="./app.js"></script>')
 writeFileSync(join(dir,'hotspot.html'),'<a href="./index.html#mitm">MITM</a>')
 assert.throws(()=>checkBuild(dir))
 writeFileSync(join(dir,'app.js'),'')
 assert.throws(()=>checkBuild(dir))
 writeFileSync(join(dir,'app.js'),'export {}')
 checkBuild(dir)
})
test("JSON 与进程退出状态必须同时成功，结构化失败保留", () => {
  const success = {
    schema: 1,
    ok: true,
    code: "service.status",
    message: "服务状态",
    data: { state: "ready" },
  };
  assert.deepEqual(
    decodeCtlResult({ out: JSON.stringify(success), err: "", code: 0 }),
    success,
  );
  assert.equal(
    decodeCtlResult({
      out: JSON.stringify(success),
      err: "terminated",
      code: 1,
    }).ok,
    false,
  );
  const failure = {
    ...success,
    ok: false,
    code: "subscription.runtime_sync_failed",
    message: "运行时同步失败",
  };
  assert.deepEqual(
    decodeCtlResult({ out: JSON.stringify(failure), err: "extra", code: 1 }),
    failure,
  );
  assert.equal(
    decodeCtlResult({ out: '{"schema":2}', err: "", code: 0 }).code,
    "transport.invalid_json",
  );
  assert.equal(
    decodeCtlResult({ out: "", err: "denied", code: 1 }).message,
    "denied",
  );
});

import { importSite } from "../src/backup.ts";
const current = {
  enabled: false,
  target_ip: "127.0.0.2",
  car_probe: true,
  certificate: "existing",
  private_key: "saved",
  routes: [{ path: "/old", json: {} }],
};
test("ESP32 导入保留缺省段，显式空列表清空接口", () => {
  const backup = `version: 1\nwifi: {}\nh2_site:\n  domain: example.test\nh2_routes:\n  - path: /hello\n    json: '{"ok":true}'\n`;
  const { site } = importSite(backup, current);
  assert.deepEqual(site, {
    ...current,
    routes: [{ path: "/hello", json: { ok: true } }],
  });
  assert.deepEqual(
    importSite("version: 1\nh2_routes: []", current).site.routes,
    [],
  );
  assert.deepEqual(
    importSite("version: 1\nh2_site:\n  domain: test.local", current).site,
    current,
  );
  assert.throws(() => importSite("version: 2\nh2_routes: []", current));
});
test("本项目备份往返恢复开关地址证书和接口", () => {
  const backup = JSON.stringify({
    format: "netproxy-mitm",
    version: 1,
    mitm: current,
  });
  assert.deepEqual(
    importSite(backup, { ...current, routes: [] }).site,
    current,
  );
});
test("ESP32 接受嵌套 JSON、空证书对和空接口段", () => {
  const sample = "h2_site: {cert: '', key: ''}\nh2_routes:\n  - path: /test\n    json: {ready: true, items: [1, 2]}";
  assert.deepEqual(importSite(sample, current).site, {
    ...current, routes: [{path: "/test", json: {ready: true, items: [1, 2]}}]
  });
  assert.deepEqual(importSite("h2_routes:", current).site.routes, []);
  assert.throws(() => importSite("h2_site: {cert: certificate}", current));
});
test("旧备份保留车机设置，新备份恢复并校验", () => {
  const legacy = { ...current };
  delete legacy.car_probe;
  const imported = importSite(JSON.stringify({ format: "netproxy-mitm", version: 1, mitm: legacy }), current).site;
  assert.equal(imported.car_probe, true);
  const oldVoice = { ...current, voice_restore: true, voice_upstream: "203.0.113.5" };
  assert.deepEqual(importSite(JSON.stringify({ format: "netproxy-mitm", version: 1, mitm: oldVoice }), current).site, current);
  const oldCurrent = { ...current, voice_restore: true, voice_upstream: "203.0.113.5" };
  assert.deepEqual(importSite("version: 1\nh2_routes: []", oldCurrent).site, { ...current, routes: [] });
  const invalid = { ...current, car_probe: "true" };
  assert.throws(() => importSite(JSON.stringify({ format: "netproxy-mitm", version: 1, mitm: invalid }), current));
});
