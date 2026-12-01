<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { A2UISurface, useMessageProcessor } from "a2ui-vue";
import { VApp } from "vuetify/components";
import { command, exportAllLogs, submitFile, type Config } from "./control";
import Mitm from "./Mitm.vue";
const current = ref(location.hash === "#mitm" ? "MITM" : "");
const panel = ref(""),
  rawURL = ref(""),
  interval = ref("0"),
  auto = ref(false);
const panelStatus = ref<"loading" | "ready" | "empty" | "error">("loading"),
  panelError = ref("");
let panelRequestVersion = 0;
const running = ref(false),
  serviceLoaded = ref(false);
const busy = ref(false),
  pageLoading = ref(false),
  appErrors = ref<Record<string, string>>({}),
  mitmError = ref(""),
  autoRevision = ref(""),
  rawLoaded = ref(false);
const errorMessage = computed(() => [appErrors.value.app, current.value === "sing-box 配置" ? appErrors.value.cores : "", current.value === "日志" ? appErrors.value.logs : "", mitmError.value].filter(Boolean).join("\n"));
const notices = ref<Record<string, string>>({});
const noticeVersions: Record<string, number> = {};
function setNotice(key: string, text: string) {
  notices.value = { ...notices.value, [key]: text };
}
const configNeedsRetry = computed(() => current.value === "sing-box 配置" && !busy.value && (!rawLoaded.value || !serviceLoaded.value || !autoRevision.value));
let activeOperations = 0;
let activePageOperations = 0;
const pageOperationVersions: Record<string, number> = {};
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
let intervalVersion = 0;
const intervalError = ref("");

function flushInterval() {
  clearTimeout(intervalTimer);
  if (pendingInterval) {
    pendingInterval = false;
    const seconds = interval.value;
    const version = intervalVersion;
    intervalSave = intervalSave.then(async () => {
      try {
        if (!/^\d+$/.test(seconds)) throw Error("请输入秒数。输入 0 可关闭自动更新。");
        await command("config", "raw", "set-interval", seconds);
        if (version === intervalVersion) intervalError.value = "";
      } catch (e) {
        if (version === intervalVersion) intervalError.value = e instanceof Error ? e.message : String(e);
      }
    });
  }
  return intervalSave;
}

function editInterval(value: string) {
  interval.value = value;
  intervalVersion++;
  pendingInterval = true;
  clearTimeout(intervalTimer);
  intervalTimer = setTimeout(flushInterval, 450);
}

async function run(fn: () => Promise<void | string>, target?: string, pageScope = "app") {
  activeOperations++;
  busy.value = true;
  const version = target ? (noticeVersions[target] = (noticeVersions[target] ?? 0) + 1) : (pageOperationVersions[pageScope] = (pageOperationVersions[pageScope] ?? 0) + 1);
  if (target) setNotice(target, "正在处理，请稍候…");
  else { activePageOperations++; pageLoading.value = true; }
  try {
    await flushInterval();
    const message = await fn();
    if (target && noticeVersions[target] === version) setNotice(target, message || "");
    if (!target && pageOperationVersions[pageScope] === version) appErrors.value = { ...appErrors.value, [pageScope]: "" };
  } catch (e) {
    const message = e instanceof Error ? e.message : String(e);
    if (target && noticeVersions[target] === version) setNotice(target, `操作失败：${message}`);
    if (!target && pageOperationVersions[pageScope] === version) appErrors.value = { ...appErrors.value, [pageScope]: message };
  } finally {
    if (!target) { activePageOperations--; pageLoading.value = activePageOperations > 0; }
    activeOperations--;
    busy.value = activeOperations > 0;
  }
}
async function refreshPanel() {
  const version = ++panelRequestVersion;
  panel.value = "";
  panelStatus.value = "loading";
  panelError.value = "";
  try {
    const result = await command<{ url: string }>("config", "raw", "panel");
    if (version !== panelRequestVersion) return;
    panel.value = result.url || "";
    panelStatus.value = panel.value ? "ready" : "empty";
  } catch (error) {
    if (version !== panelRequestVersion) return;
    panelError.value = error instanceof Error ? error.message : String(error);
    panelStatus.value = "error";
  }
}
async function refresh() {
  // 面板地址独立读取，服务状态或其他配置失败时仍可展示真实状态。
  void refreshPanel();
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
  return `日志包已保存到 ${path}`;
}
function open(name: string) {
  mitmError.value = "";
  if (name === "sing-box 面板") {
    if (panel.value) location.assign(panel.value);
    return;
  }
  current.value = name;
  if (name === "日志") void run(logs, undefined, "logs");
  if (name === "sing-box 配置") void run(refreshCores, undefined, "cores");
}
const processor = useMessageProcessor();
const menuSurface = "navigation";
const catalogId = "https://a2ui.org/specification/v0_9/basic_catalog.json";
processor.processMessages([{ version: "v0.9", createSurface: { surfaceId: menuSurface, catalogId } }]);
function updateMenu() {
  const panelHint = panelStatus.value === "loading" ? "正在读取面板地址…"
    : panelStatus.value === "empty" ? "配置中没有可用的面板地址"
    : panelStatus.value === "error" ? `读取面板地址失败：${panelError.value}` : "";
  const components: Record<string, unknown>[] = [
    { id: "root", component: "Column", children: names.flatMap((_, index) => index === 1
      ? [`menu-${index}`, ...(panelHint ? ["panel-hint"] : []), ...(panelStatus.value === "error" ? ["panel-retry"] : [])]
      : [`menu-${index}`]) },
  ];
  names.forEach((name, index) => {
    const id = `menu-${index}`;
    components.push({ id, component: "Button", child: `${id}-text`, variant: "borderless", disabled: name === "sing-box 面板" && !panel.value, action: { event: { name: "open", context: { name } } } });
    components.push({ id: `${id}-text`, component: "Text", text: name });
  });
  if (panelHint) components.push({ id: "panel-hint", component: "Text", text: panelHint, variant: "caption" });
  if (panelStatus.value === "error") {
    components.push({ id: "panel-retry", component: "Button", child: "panel-retry-text", variant: "borderless", action: { event: { name: "retry-panel" } } });
    components.push({ id: "panel-retry-text", component: "Text", text: "重试读取面板地址" });
  }
  processor.processMessages([{ version: "v0.9", updateComponents: { surfaceId: menuSurface, components: components as Array<{ component: string }> } }]);
}
watch([panel, panelStatus, panelError], updateMenu, { immediate: true });
const unsubscribeMenu = processor.onEvent(({ message: event, resolve }) => {
  if (event.action.surfaceId !== menuSurface) return;
  if (event.action.name === "retry-panel") { void refreshPanel(); resolve([]); return; }
  if (event.action.name !== "open") return;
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
      void run(async () => { await command("service", value ? "start" : "stop"); await refresh(); }, "running").finally(syncModels);
    }
  }),
  configModel.subscribe<boolean>("/auto", value => {
    if (!syncing && value !== undefined && value !== auto.value) void saveAuto(value).finally(syncModels);
  }),
  configModel.subscribe<string>("/url", value => { if (!syncing && value !== undefined) rawURL.value = value; }),
  configModel.subscribe<string>("/interval", value => { if (!syncing && value !== undefined && value !== interval.value) editInterval(value); }),
  configModel.subscribe<string[]>("/channel", value => { if (!syncing && value?.[0]) { channel.value = value[0]; setNotice("switch", ""); } }),
  logsModel.subscribe<string[]>("/kind", value => {
    if (!syncing && value?.[0] && value[0] !== logKind.value) { logKind.value = value[0]; void run(logs, "kind"); }
  }),
];
onUnmounted(() => subscriptions.forEach(subscription => subscription.unsubscribe()));
watch([running, auto, rawURL, interval, channel, logKind], syncModels, { immediate: true });

type SurfaceComponent = { component: string; [key: string]: unknown };
function renderPage(surfaceId: string, components: SurfaceComponent[]) {
  processor.processMessages([{ version: "v0.9", updateComponents: { surfaceId, components } }]);
}
function textNode(id: string, text: string): SurfaceComponent { return { id, component: "Text", text }; }
function actionNodes(id: string, text: string, disabled = false): SurfaceComponent[] {
  return [{ id, component: "Button", child: `${id}-label`, disabled, action: { event: { name: id } } }, textNode(`${id}-label`, text)];
}
function noticeNode(id: string): SurfaceComponent {
  return { id: `${id}-notice`, component: "Text", text: notices.value[id] || "", variant: "caption" };
}
function updateConfigSurface() {
  const isActive = channel.value === versions.value.active_channel;
  const showSwitch = !!versions.value[channel.value] && (!isActive || !!notices.value.switch);
  renderPage(configSurface, [
    { id: "root", component: "Column", children: ["service-section", "source-section", "core-section"] },
    { id: "service-section", component: "Column", children: ["running", "running-notice", "auto", "auto-notice"] },
    { id: "source-section", component: "Column", children: ["url", "interval", "interval-error", "update", "update-notice", "import", "import-notice", "clear", "clear-notice"] },
    { id: "core-section", component: "Column", children: ["heading", "active", "channel", "downloaded", "download", "download-notice", ...(showSwitch ? ["switch"] : []), "switch-notice"] },
    { id: "running", component: "CheckBox", label: "服务", value: { path: "/running" } },
    { id: "auto", component: "CheckBox", label: "开机启动", value: { path: "/auto" } },
    { id: "url", component: "TextField", label: "配置 URL", value: { path: "/url" } },
    { id: "interval", component: "TextField", label: "更新间隔（秒，0 表示关闭自动更新）", value: { path: "/interval" }, variant: "number" },
    { id: "interval-error", component: "Text", text: intervalError.value, variant: "caption" },
    ...["running", "auto", "update", "import", "clear", "download", "switch"].map(noticeNode),
    ...actionNodes("update", "从 URL 更新"), ...actionNodes("import", "导入文件"), ...actionNodes("clear", "清除下载缓存"),
    { id: "heading", component: "Text", text: "sing-box 核心", variant: "h3" }, textNode("active", `当前版本 ${versions.value.active || "未知"}`),
    { id: "channel", component: "ChoicePicker", label: "渠道", value: { path: "/channel" }, options: [{ label: "正式版", value: "stable" }, { label: "测试版", value: "testing" }] },
    textNode("downloaded", `已下载 ${versions.value[channel.value] || "尚未下载"}`), ...actionNodes("download", "更新核心"),
    ...(showSwitch ? actionNodes("switch", "切换核心", isActive) : []),
  ]);
}
function updateLogsSurface() {
  renderPage(logsSurface, [
    { id: "root", component: "Column", children: ["kind", "kind-notice", "reload", "reload-notice", "export", "export-notice", "hint", "content"] },
    { id: "kind", component: "ChoicePicker", label: "日志类型", value: { path: "/kind" }, options: [{ label: "sing-box", value: "core" }, { label: "模块服务", value: "service" }, { label: "配置更新", value: "config" }, { label: "MITM / HTTPS", value: "mitm" }] },
    ...actionNodes("reload", "刷新日志"), ...actionNodes("export", "导出全部日志"),
    ...["kind", "reload", "export"].map(noticeNode),
    textNode("hint", "打包所有日志及轮转文件。"), textNode("content", logText.value || "暂无日志"),
  ]);
}
watch([versions, channel, intervalError, notices], updateConfigSurface, { immediate: true });
watch([logText, notices], updateLogsSurface, { immediate: true });
function updateChrome() {
  renderPage(headerSurface, [
    { id: "root", component: "Column", children: [...(current.value ? ["back"] : []), "title"] },
    ...(current.value ? actionNodes("back", "‹ 返回") : []),
    { id: "title", component: "Text", text: current.value || "NetProxy", variant: "h1" },
  ]);
  renderPage(statusSurface, [
    { id: "root", component: "Column", children: [...(pageLoading.value ? ["busy"] : []), ...(errorMessage.value ? ["error"] : []), ...(configNeedsRetry.value ? ["retry-refresh"] : [])] },
    ...(pageLoading.value ? [textNode("busy", "正在处理，请稍候…")] : []),
    ...(errorMessage.value ? [textNode("error", errorMessage.value)] : []),
    ...(configNeedsRetry.value ? actionNodes("retry-refresh", "重试读取配置") : []),
  ]);
}
watch([current, pageLoading, errorMessage, configNeedsRetry], updateChrome, { immediate: true });
const fileInput = ref<HTMLInputElement | null>(null);
const unsubscribePages = processor.onEvent(({ message: event, resolve }) => {
  const surface = event.action.surfaceId, action = event.action.name;
  if (surface === headerSurface && action === "back") {
    current.value = ""; mitmError.value = ""; void run(refresh); resolve([]); return;
  }
  if (surface === statusSurface && action === "retry-refresh") {
    if (!busy.value) void run(refresh);
    resolve([]); return;
  }
  if (surface !== configSurface && surface !== logsSurface) return;
  if (busy.value) { resolve([]); return; }
  if (surface === logsSurface) {
    if (action === "reload") void run(logs, "reload");
    if (action === "export") void run(exportLog, "export");
  } else {
    if (action === "update") void run(update, "update");
    if (action === "import") fileInput.value?.click();
    if (action === "clear") void run(async () => { await command("config", "raw", "clear-cache"); return "下载缓存已清除"; }, "clear");
    if (action === "download") void run(async () => { await command("core", "update", channel.value); await refreshCores(); return "核心已下载"; }, "download");
    if (action === "switch") void run(async () => { await command("core", "switch", channel.value); await refreshCores(); return "核心已切换"; }, "switch");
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
    return "已保存";
  }, "auto");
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
  return "配置已更新";
}
async function importFile(e: Event) {
  const input = e.target as HTMLInputElement;
  const file = input.files?.[0];
  input.value = "";
  if (!file) return;
  await run(async () => {
    await submitFile(["config", "raw", "import"], await file.text());
    await refresh();
    return "已导入文件";
  }, "import");
}
onMounted(() => run(refresh));
</script>
<template>
  <VApp>
    <main class="app-content">
      <div v-if="pageLoading || errorMessage || configNeedsRetry" class="app-notice" :class="{ 'app-notice--error': errorMessage }" role="status">
        <A2UISurface :surface-id="statusSurface" />
      </div>
      <header class="app-header"><A2UISurface :surface-id="headerSurface" /></header>
      <section v-if="!current" class="app-panel navigation-page">
        <A2UISurface :surface-id="menuSurface" />
      </section>
      <Mitm v-else-if="current === 'MITM'" @page-error="mitmError = $event" />
      <section v-else-if="current === 'sing-box 配置'" class="app-panel config-page">
        <fieldset :disabled="busy || !rawLoaded || !serviceLoaded || !autoRevision">
          <A2UISurface :surface-id="configSurface" />
          <input ref="fileInput" type="file" hidden @change="importFile" />
        </fieldset>
      </section>
      <section v-else-if="current === '日志'" class="app-panel logs-page">
        <fieldset :disabled="busy"><A2UISurface :surface-id="logsSurface" /></fieldset>
      </section>
    </main>
  </VApp>
</template>
<style>
:root {
  font-family: Roboto, system-ui, sans-serif;
}
body {
  margin: 0;
}
.v-application {
  background: rgb(var(--v-theme-background));
  color: rgb(var(--v-theme-on-background));
}
.app-content {
  width: min(100%, 760px);
  margin-inline: auto;
  padding: max(20px, env(safe-area-inset-top)) clamp(16px, 4vw, 32px)
    max(32px, env(safe-area-inset-bottom));
}
.app-header {
  margin-bottom: 20px;
}
.app-header a2ui-column > section {
  gap: 12px;
}
.app-panel {
  min-width: 0;
  padding: clamp(16px, 4vw, 28px);
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 24px;
  background: rgb(var(--v-theme-surface));
  color: rgb(var(--v-theme-on-surface));
  box-shadow: 0 2px 12px rgba(var(--v-theme-on-surface), 0.04);
}
.app-notice {
  margin-bottom: 16px;
  padding: 12px 16px;
  border-radius: 16px;
  background: rgba(var(--v-theme-primary), 0.08);
  color: rgb(var(--v-theme-on-surface));
  overflow-wrap: anywhere;
}
.app-notice--error {
  background: rgba(var(--v-theme-error), 0.1);
  color: rgb(var(--v-theme-error));
}
.app-panel fieldset {
  min-width: 0;
  margin: 0;
  padding: 0;
  border: 0;
}
.app-panel a2ui-column > section {
  gap: 16px;
}
.config-page > fieldset > a2ui-surface > a2ui-column > section,
.mitm-settings > fieldset > a2ui-surface > a2ui-column > section {
  gap: 28px;
}
.navigation-page .material-a2ui-button {
  display: block;
}
.navigation-page .material-a2ui-button .v-btn {
  width: 100%;
  justify-content: flex-start;
}
.logs-page > fieldset > a2ui-surface,
.logs-page a2ui-column > section {
  height: auto;
  max-height: none;
  overflow: visible;
}
.logs-page pre {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 60vh;
  overflow: auto;
  margin: 12px 0 0;
  padding: 16px;
  border-radius: 16px;
  background: rgba(var(--v-theme-on-surface), 0.06);
  color: rgb(var(--v-theme-on-surface));
  font: 12px/1.6 ui-monospace, monospace;
  -webkit-overflow-scrolling: touch;
}
@media (max-width: 380px) {
  .app-content { padding-inline: 12px; }
  .app-panel { border-radius: 20px; }
}
</style>
