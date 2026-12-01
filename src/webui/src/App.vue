<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { A2UISurface, useMessageProcessor } from "a2ui-vue";
import { command, exportAllLogs, submitFile, type Config } from "./control";
import Mitm from "./Mitm.vue";
const current = ref(location.hash === "#mitm" ? "MITM" : "");
const panel = ref(""),
  rawURL = ref(""),
  interval = ref("0"),
  auto = ref(false);
const running = ref(false),
  serviceLoaded = ref(false);
const busy = ref(false),
  message = ref(""),
  errorMessage = ref(""),
  autoRevision = ref(""),
  rawLoaded = ref(false);
const configNeedsRetry = computed(() => current.value === "sing-box 配置" && !busy.value && (!rawLoaded.value || !serviceLoaded.value || !autoRevision.value));
let activeOperations = 0;
const logKind = ref("core"),
  logText = ref("");
const channel = ref("stable"),
  versions = ref<Record<string, string>>({});
async function refreshCores() {
  versions.value = await command<Record<string, string>>("core", "status");
}
const names = ["sing-box 配置", "sing-box 面板", "MITM", "日志"];
let intervalTimer: ReturnType<typeof setTimeout> | undefined;
let intervalSave: Promise<void> = Promise.resolve();
let pendingInterval = false;
const intervalError = ref("");

function flushInterval() {
  clearTimeout(intervalTimer);
  if (pendingInterval) {
    pendingInterval = false;
    const seconds = interval.value;
    intervalSave = intervalSave.then(async () => {
      try {
        if (!/^\d+$/.test(seconds)) throw Error("请输入秒数。输入 0 可关闭自动更新。");
        await command("config", "raw", "set-interval", seconds);
        intervalError.value = "";
      } catch (e) {
        intervalError.value = e instanceof Error ? e.message : String(e);
      }
    });
  }
  return intervalSave;
}

function editInterval(value: string) {
  interval.value = value;
  pendingInterval = true;
  clearTimeout(intervalTimer);
  intervalTimer = setTimeout(flushInterval, 450);
}

async function run(fn: () => Promise<void>) {
  activeOperations++;
  busy.value = true;
  message.value = "";
  errorMessage.value = "";
  try {
    await flushInterval();
    await fn();
  } catch (e) {
    errorMessage.value = e instanceof Error ? e.message : String(e);
  } finally {
    activeOperations--;
    busy.value = activeOperations > 0;
  }
}
async function refresh() {
  const status = await command<{ pid?: number }>("service", "status");
  running.value = Boolean(status.pid);
  serviceLoaded.value = true;
  const raw = await command<{
    url: string;
    interval: number;
  }>("config", "raw", "show");
  rawURL.value = raw.url;
  interval.value = String(raw.interval);
  rawLoaded.value = true;
  const conf = await command<Config>("config", "read", "module/auto_start");
  autoRevision.value = conf.revision;
  auto.value = JSON.parse(conf.content).auto_start;
  panel.value = (await command<{ url: string }>("config", "raw", "panel")).url;
}
async function logs() {
  const data = await command<{ content: string }>(
    "logs",
    "show",
    logKind.value,
  );
  logText.value = data.content || "暂无日志";
}
async function exportLog() {
  const path = await exportAllLogs();
  message.value = `日志包已保存到 ${path}`;
}
function open(name: string) {
  message.value = "";
  errorMessage.value = "";
  if (name === "sing-box 面板") {
    if (panel.value) location.assign(panel.value);
    return;
  }
  current.value = name;
  if (name === "日志") void run(logs);
  if (name === "sing-box 配置") void run(refreshCores);
}
const processor = useMessageProcessor();
const menuSurface = "navigation";
const catalogId = "https://a2ui.org/specification/v0_9/basic_catalog.json";
processor.processMessages([{ version: "v0.9", createSurface: { surfaceId: menuSurface, catalogId } }]);
function updateMenu() {
  const components: Record<string, unknown>[] = [
    { id: "root", component: "Column", children: names.map((_, index) => `menu-${index}`) },
  ];
  names.forEach((name, index) => {
    const id = `menu-${index}`;
    if (name === "sing-box 面板" && !panel.value) {
      components.push({ id, component: "Text", text: "sing-box 面板 · 配置中没有面板地址" });
    } else {
      components.push({ id, component: "Button", child: `${id}-text`, variant: "borderless", action: { event: { name: "open", context: { name } } } });
      components.push({ id: `${id}-text`, component: "Text", text: name });
    }
  });
  processor.processMessages([{ version: "v0.9", updateComponents: { surfaceId: menuSurface, components: components as Array<{ component: string }> } }]);
}
watch(panel, updateMenu, { immediate: true });
const unsubscribeMenu = processor.onEvent(({ message: event, resolve }) => {
  if (event.action.surfaceId !== menuSurface || event.action.name !== "open") return;
  open(String(event.action.context.name));
  resolve([]);
});
onUnmounted(unsubscribeMenu);
// Each page is an A2UI surface. Form values live in the surface data model;
// the host owns persistence and handles only the actions exposed below.
const configSurface = "configuration", logsSurface = "logs", headerSurface = "header", statusSurface = "status";
for (const surfaceId of [configSurface, logsSurface, headerSurface, statusSurface]) {
  processor.processMessages([{ version: "v0.9", createSurface: { surfaceId, catalogId } }]);
}
const configModel = processor.getSurface(configSurface)!.dataModel;
const logsModel = processor.getSurface(logsSurface)!.dataModel;
let syncing = false;
function syncModels() {
  syncing = true;
  configModel.set("/running", running.value).set("/auto", auto.value)
    .set("/url", rawURL.value).set("/interval", interval.value).set("/channel", [channel.value]);
  logsModel.set("/kind", [logKind.value]);
  syncing = false;
}
const subscriptions = [
  configModel.subscribe<boolean>("/running", value => {
    if (!syncing && value !== undefined && value !== running.value) {
      void run(async () => { await command("service", value ? "start" : "stop"); await refresh(); }).finally(syncModels);
    }
  }),
  configModel.subscribe<boolean>("/auto", value => {
    if (!syncing && value !== undefined && value !== auto.value) void saveAuto(value).finally(syncModels);
  }),
  configModel.subscribe<string>("/url", value => { if (!syncing && value !== undefined) rawURL.value = value; }),
  configModel.subscribe<string>("/interval", value => { if (!syncing && value !== undefined && value !== interval.value) editInterval(value); }),
  configModel.subscribe<string[]>("/channel", value => { if (!syncing && value?.[0]) channel.value = value[0]; }),
  logsModel.subscribe<string[]>("/kind", value => {
    if (!syncing && value?.[0] && value[0] !== logKind.value) { logKind.value = value[0]; void run(logs); }
  }),
];
onUnmounted(() => subscriptions.forEach(subscription => subscription.unsubscribe()));
watch([running, auto, rawURL, interval, channel, logKind], syncModels, { immediate: true });

type SurfaceComponent = { component: string; [key: string]: unknown };
function renderPage(surfaceId: string, components: SurfaceComponent[]) {
  processor.processMessages([{ version: "v0.9", updateComponents: { surfaceId, components } }]);
}
function textNode(id: string, text: string): SurfaceComponent { return { id, component: "Text", text }; }
function actionNodes(id: string, text: string): SurfaceComponent[] {
  return [{ id, component: "Button", child: `${id}-label`, action: { event: { name: id } } }, textNode(`${id}-label`, text)];
}
function updateConfigSurface() {
  const children = ["running", "auto", "url", "interval", ...(intervalError.value ? ["interval-error"] : []), "update", "import", "clear", "heading", "active", "channel", "downloaded", "download", ...(versions.value[channel.value] && channel.value !== versions.value.active_channel ? ["switch"] : [])];
  renderPage(configSurface, [
    { id: "root", component: "Column", children },
    { id: "running", component: "CheckBox", label: "服务", value: { path: "/running" } },
    { id: "auto", component: "CheckBox", label: "开机启动", value: { path: "/auto" } },
    { id: "url", component: "TextField", label: "配置 URL", value: { path: "/url" } },
    { id: "interval", component: "TextField", label: "更新间隔（秒，0 表示关闭自动更新）", value: { path: "/interval" }, variant: "number" },
    ...(intervalError.value ? [textNode("interval-error", intervalError.value)] : []),
    ...actionNodes("update", "从 URL 更新"), ...actionNodes("import", "导入文件"), ...actionNodes("clear", "清除下载缓存"),
    textNode("heading", "sing-box 核心"), textNode("active", `当前版本 ${versions.value.active || "未知"}`),
    { id: "channel", component: "ChoicePicker", label: "渠道", value: { path: "/channel" }, options: [{ label: "正式版", value: "stable" }, { label: "测试版", value: "testing" }] },
    textNode("downloaded", `已下载 ${versions.value[channel.value] || "尚未下载"}`), ...actionNodes("download", "更新核心"),
    ...(versions.value[channel.value] && channel.value !== versions.value.active_channel ? actionNodes("switch", "切换核心") : []),
  ]);
}
function logCodeBlock(content: string) {
  // A2UI Text uses Markdown. A fence longer than any run in the log keeps the
  // entire value literal, including links and backticks.
  const runs = content.match(/`+/g) || [];
  const fence = "`".repeat(runs.reduce((length, run) => Math.max(length, run.length + 1), 3));
  return `${fence}\n${content}\n${fence}`;
}
function updateLogsSurface() {
  renderPage(logsSurface, [
    { id: "root", component: "Column", children: ["kind", "reload", "export", "hint", "content"] },
    { id: "kind", component: "ChoicePicker", label: "日志类型", value: { path: "/kind" }, options: [{ label: "sing-box", value: "core" }, { label: "模块服务", value: "service" }, { label: "配置更新", value: "config" }, { label: "MITM / HTTPS", value: "mitm" }] },
    ...actionNodes("reload", "刷新日志"), ...actionNodes("export", "导出全部日志"),
    textNode("hint", "打包所有日志及轮转文件。"), textNode("content", logCodeBlock(logText.value || "暂无日志")),
  ]);
}
watch([versions, channel, intervalError], updateConfigSurface, { immediate: true });
watch(logText, updateLogsSurface, { immediate: true });
function updateChrome() {
  renderPage(headerSurface, [
    { id: "root", component: "Column", children: [...(current.value ? ["back"] : []), "title"] },
    ...(current.value ? actionNodes("back", "‹ 返回") : []),
    { id: "title", component: "Text", text: current.value || "NetProxy", variant: "h1" },
  ]);
  renderPage(statusSurface, [
    { id: "root", component: "Column", children: [...(busy.value ? ["busy"] : []), ...(errorMessage.value ? ["error"] : []), ...(message.value ? ["message"] : []), ...(configNeedsRetry.value ? ["retry-refresh"] : [])] },
    ...(busy.value ? [textNode("busy", "正在处理，请稍候…")] : []),
    ...(errorMessage.value ? [textNode("error", errorMessage.value)] : []),
    ...(message.value ? [textNode("message", message.value)] : []),
    ...(configNeedsRetry.value ? actionNodes("retry-refresh", "重试读取配置") : []),
  ]);
}
watch([current, busy, errorMessage, message, configNeedsRetry], updateChrome, { immediate: true });
const fileInput = ref<HTMLInputElement | null>(null);
const unsubscribePages = processor.onEvent(({ message: event, resolve }) => {
  const surface = event.action.surfaceId, action = event.action.name;
  if (surface === headerSurface && action === "back") {
    current.value = ""; message.value = ""; void run(refresh); resolve([]); return;
  }
  if (surface === statusSurface && action === "retry-refresh") {
    if (!busy.value) void run(refresh);
    resolve([]); return;
  }
  if (surface !== configSurface && surface !== logsSurface) return;
  if (busy.value) { resolve([]); return; }
  if (surface === logsSurface) {
    if (action === "reload") void run(logs);
    if (action === "export") void run(exportLog);
  } else {
    if (action === "update") void run(update);
    if (action === "import") fileInput.value?.click();
    if (action === "clear") void run(async () => { await command("config", "raw", "clear-cache"); message.value = "下载缓存已清除"; });
    if (action === "download") void run(async () => { await command("core", "update", channel.value); await refreshCores(); message.value = "核心已下载"; });
    if (action === "switch") void run(async () => { await command("core", "switch", channel.value); await refreshCores(); message.value = "核心已切换"; });
  }
  resolve([]);
});
onUnmounted(unsubscribePages);
async function saveAuto(value: boolean) {
  await run(async () => {
    await submitFile(
      [
        "config",
        "apply",
        "--revision",
        autoRevision.value,
        "module/auto_start",
      ],
      JSON.stringify({ auto_start: value }),
    );
    await refresh();
    message.value = "已保存";
  });
}
async function update() {
  await command(
    "config",
    "raw",
    "set",
    "--interval",
    String(interval.value),
    rawURL.value,
  );
  await command("config", "raw", "update", "--force");
  await command("config", "raw", "enable");
  await refresh();
  message.value = "配置已更新";
}
async function importFile(e: Event) {
  const input = e.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;
  await run(async () => {
    await submitFile(["config", "raw", "import"], await file.text());
    await refresh();
    message.value = "已导入文件";
  });
}
onMounted(() => run(refresh));
</script>
<template>
  <main>
    <header><A2UISurface :surface-id="headerSurface" /></header>
    <div v-if="busy || errorMessage || message || configNeedsRetry" :class="{ 'form-error': errorMessage }" role="status">
      <A2UISurface :surface-id="statusSurface" />
    </div>
    <A2UISurface v-if="!current" :surface-id="menuSurface" />
    <Mitm v-else-if="current === 'MITM'" />
    <section v-else-if="current === 'sing-box 配置'">
      <fieldset :disabled="busy || !rawLoaded || !serviceLoaded || !autoRevision">
        <A2UISurface :surface-id="configSurface" />
        <input ref="fileInput" type="file" hidden @change="importFile" />
      </fieldset>
    </section>
    <section v-else-if="current === '日志'" class="logs-page">
      <fieldset :disabled="busy"><A2UISurface :surface-id="logsSurface" /></fieldset>
    </section>
  </main>
</template>
<style>
:root {
  font-family: Roboto, system-ui, sans-serif;
  color: #1c1c1e;
  background: #f2f2f7;
  --van-primary-color: #007aff;
}
body {
  margin: 0;
}
main {
  max-width: 680px;
  margin: auto;
  padding: clamp(16px, 4vw, 32px);
}
header {
  margin: 1.5rem 0;
}
header button {
  border: 0;
  background: none;
  color: #007aff;
  font-size: 1rem;
}
h1 {
  font-size: 2rem;
}
main > section {
  background: white;
  padding: 1rem;
  border-radius: 16px;
}
fieldset {
  border: 0;
  padding: 0;
  min-width: 0;
}
main > section > label {
  display: flex;
  gap: 0.7rem;
  align-items: center;
  justify-content: space-between;
  padding: 12px 0;
  flex-wrap: wrap;
}
button,
.van-button {
  margin: 4px;
}
input,
select {
  max-width: 100%;
}
.form-error {
  color: #b42318;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.muted {
  opacity: 0.55;
}
pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 60vh;
  overflow: auto;
  padding: 14px;
  border-radius: 10px;
  background: #f2f2f7;
  font-size: 12px;
  line-height: 1.5;
  -webkit-overflow-scrolling: touch;
}
.van-cell-group--inset {
  margin: 0;
}
 .logs-page a2ui-text:last-child {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 60vh;
  overflow: auto;
  padding: 14px;
  border-radius: 10px;
  background: #f2f2f7;
  font: 12px/1.5 monospace;
  -webkit-overflow-scrolling: touch;
}
section h2 {
  margin: 0 0 10px;
}
</style>
