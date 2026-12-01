<script setup lang="ts">
import { ref, watch, onBeforeUnmount, onMounted } from "vue";
import { A2UISurface, useMessageProcessor, useA2UIConfig } from "a2ui-vue";
import { command, saveMitmBackup, submitFile, type Config } from "./control";
import { importSite, type Site } from "./backup";

const site = ref<Site>({
  enabled: false,
  target_ip: "192.2.0.1",
  car_probe: false,
  voice_restore: false,
  voice_upstream: "",
  certificate: "",
  private_key: "",
  routes: [],
});
const revision = ref(""),
  message = ref(""),
  errorMessage = ref(""),
  saveError = ref(""),
  listenerStatus = ref(""),
  listenerError = ref(false),
  busy = ref(false);
const rows = ref<{ path: string; body: string }[]>([]);
const processor = useMessageProcessor();
const surfaceId = "mitm";
processor.processMessages([{ version: "v0.9", createSurface: { surfaceId, catalogId: useA2UIConfig().catalogId } }]);
const model = processor.getSurface(surfaceId)!.dataModel;
const fileInput = ref<HTMLInputElement | null>(null);
let syncingModel = false;
let modelSubscriptions: Array<{ unsubscribe(): void }> = [];
function renderSurface() {
  if (!revision.value) {
    processor.processMessages([{ version: "v0.9", updateComponents: { surfaceId, components: [
      { id: "root", component: "Column", children: ["busy", "error", "retry-read"] },
      { id: "busy", component: "Text", text: busy.value ? "正在处理，请稍候…" : "" },
      { id: "error", component: "Text", text: errorMessage.value },
      { id: "retry-read", component: "Button", child: "retry-read-text", action: { event: { name: "retry-read" } } },
      { id: "retry-read-text", component: "Text", text: "重试读取设置" },
    ] } }]);
    return;
  }
  const children = ["busy", "status", "error", "save-error", "enabled", "target", "certificate", "private-key", "routes-heading", "routes-note"];
  const components: Array<{ id: string; component: string; [key: string]: unknown }> = [
    { id: "busy", component: "Text", text: busy.value ? "正在处理，请稍候…" : "" },
    { id: "status", component: "Text", text: listenerStatus.value },
    { id: "error", component: "Text", text: errorMessage.value },
    { id: "save-error", component: "Text", text: saveError.value },
    { id: "enabled", component: "CheckBox", label: "MITM", value: { path: "/enabled" } },
    { id: "target", component: "TextField", label: "目标 IPv4", value: { path: "/target_ip" } },
    { id: "certificate", component: "TextField", label: "证书链（PEM）", variant: "longText", value: { path: "/certificate" } },
    { id: "private-key", component: "TextField", label: "私钥（PEM）", variant: "longText", value: { path: "/private_key" } },
    { id: "routes-heading", component: "Text", text: "自定义接口", variant: "h3" },
    { id: "routes-note", component: "Text", text: rows.value.length ? "为 HTTPS 请求设置 JSON 响应。" : "尚未添加接口。" },
  ];
  rows.value.forEach((_, i) => {
    const path = `route-${i}`;
    children.push(`${path}-path`, `${path}-body`, `${path}-delete`);
    components.push(
      { id: `${path}-path`, component: "TextField", label: "路径", value: { path: `/routes/${i}/path` } },
      { id: `${path}-body`, component: "TextField", label: "JSON 响应", variant: "longText", value: { path: `/routes/${i}/body` } },
      { id: `${path}-delete`, component: "Button", child: `${path}-delete-text`, action: { event: { name: "delete-route", context: { index: i } } } },
      { id: `${path}-delete-text`, component: "Text", text: "删除接口" },
    );
  });
  if (rows.value.length < 8) children.push("add-route");
  children.push("car-heading", "car-probe", "car-probe-note", "voice", "voice-note", "backup-heading", "backup-note", "import", "export", "message");
  components.push(
    { id: "add-route", component: "Button", child: "add-route-text", action: { event: { name: "add-route" } } },
    { id: "add-route-text", component: "Text", text: "添加接口" },
    { id: "car-heading", component: "Text", text: "车机", variant: "h3" },
    { id: "car-probe", component: "CheckBox", label: "联网检测应答", value: { path: "/car_probe" } },
    { id: "car-probe-note", component: "Text", text: "在 sing-box 中将 connman.vn.cloud.tesla.cn 和 www.baidu.cn 解析到目标 IPv4，并确保车机 DNS 和 HTTP 流量到达该地址。此功能不提供互联网连接。" },
    { id: "voice", component: "CheckBox", label: "恢复语音", value: { path: "/voice_restore" } },
    { id: "voice-note", component: "Text", text: "语音令牌请求会通过 223.5.5.5 DoH 解析 TLS 域名，随后 3 秒内的新 HTTPS 连接将透传。其他连接也可能透传；出站网络需要能访问 DoH 和目标服务器。" },
    { id: "backup-heading", component: "Text", text: "备份", variant: "h3" },
    { id: "backup-note", component: "Text", text: "备份包含证书和私钥，请妥善保管。" },
    { id: "import", component: "Button", child: "import-text", action: { event: { name: "import" } } },
    { id: "import-text", component: "Text", text: "导入备份" },
    { id: "export", component: "Button", child: "export-text", action: { event: { name: "export" } } },
    { id: "export-text", component: "Text", text: "导出备份" },
    { id: "message", component: "Text", text: message.value },
    { id: "root", component: "Column", children },
  );
  processor.processMessages([{ version: "v0.9", updateComponents: { surfaceId, components } }]);
}
function syncModel(s: Site) {
  modelSubscriptions.forEach((subscription) => subscription.unsubscribe());
  syncingModel = true;
  try {
    processor.processMessages([{ version: "v0.9", updateDataModel: { surfaceId, path: "/", value: {
      enabled: s.enabled, target_ip: s.target_ip, certificate: s.certificate, private_key: s.private_key,
      car_probe: s.car_probe ?? false, voice_restore: s.voice_restore ?? false, routes: rows.value.map((row) => ({ ...row })),
    } } }]);
  } finally { syncingModel = false; }
  const bind = <T,>(path: string, apply: (value: T) => void) => model.subscribe<T>(path, (value) => {
    if (!syncingModel && revision.value && value !== undefined) apply(value);
  });
  modelSubscriptions = [
    bind<boolean>("/enabled", (v) => { site.value.enabled = v; }),
    bind<string>("/target_ip", (v) => { site.value.target_ip = v; }),
    bind<string>("/certificate", (v) => { site.value.certificate = v; }),
    bind<string>("/private_key", (v) => { site.value.private_key = v; }),
    bind<boolean>("/car_probe", (v) => { site.value.car_probe = v; }),
    bind<boolean>("/voice_restore", (v) => { site.value.voice_restore = v; }),
    ...rows.value.flatMap((_, i) => [
      bind<string>(`/routes/${i}/path`, (v) => { if (rows.value[i]) rows.value[i].path = v; }),
      bind<string>(`/routes/${i}/body`, (v) => { if (rows.value[i]) rows.value[i].body = v; }),
    ]),
  ];
}
const unsubscribeActions = processor.onEvent(({ message: event, resolve }) => {
  if (event.action.surfaceId !== surfaceId) return;
  if (busy.value) { resolve([]); return; }
  switch (event.action.name) {
    case "retry-read": void run(read); break;
    case "add-route":
      if (rows.value.length < 8) rows.value.push({ path: "", body: "{}" });
      syncModel(site.value); renderSurface(); break;
    case "delete-route": {
      const index = Number(event.action.context.index);
      if (Number.isInteger(index) && index >= 0 && index < rows.value.length) rows.value.splice(index, 1);
      syncModel(site.value); renderSurface(); break;
    }
    case "import": fileInput.value?.click(); break;
    case "export": void run(backup); break;
  }
  resolve([]);
});
watch([busy, listenerStatus, errorMessage, saveError, message], () => {
  processor.processMessages([{ version: "v0.9", updateComponents: { surfaceId, components: [
    { id: "busy", component: "Text", text: busy.value ? "正在处理，请稍候…" : "" },
    { id: "status", component: "Text", text: listenerStatus.value },
    { id: "error", component: "Text", text: errorMessage.value },
    { id: "save-error", component: "Text", text: saveError.value },
    { id: "message", component: "Text", text: message.value },
  ] } }]);
});
watch(revision, renderSurface);

function fill(s: Site) {
  site.value = s;
  rows.value = (s.routes ?? []).map((r) => ({
    path: r.path,
    body: JSON.stringify(r.json, null, 2),
  }));
  syncModel(s);
  renderSurface();
}
function draft(): Site {
  return {
    enabled: site.value.enabled,
    target_ip: site.value.target_ip,
    car_probe: site.value.car_probe ?? false,
    voice_restore: site.value.voice_restore ?? false,
    voice_upstream: site.value.voice_upstream ?? "",
    certificate: site.value.certificate,
    private_key: site.value.private_key,
    routes: rows.value.map((r) => ({ path: r.path, json: JSON.parse(r.body) })),
  };
}
function showSaved(data: Config) {
  const s = JSON.parse(data.content);
  fill({ ...s, target_ip: s.target_ip || "192.2.0.1" });
  persisted = JSON.stringify(draft());
  revision.value = data.revision;
  showStatus(data.status);
}
function showStatus(raw: string) {
  const status = JSON.parse(raw) as { state?: string; message?: string };
  listenerError.value = status.state === "error";
  listenerStatus.value = status.message || "后台状态暂不可用";
}
let statusReading = false;
async function refreshListenerStatus() {
  if (statusReading || !revision.value) return;
  statusReading = true;
  try {
    const data = await command<Config>("config", "read", "mitm");
    showStatus(data.status);
  } catch {
    listenerStatus.value = "后台状态暂不可用";
    listenerError.value = false;
  } finally {
    statusReading = false;
  }
}
function readSettings() {
  return command<Config>("config", "read", "--include-private", "mitm");
}
async function read() {
  showSaved(await readSettings());
}
function applySettings(payload: string) {
  if (!revision.value) throw Error("缺少配置版本，请重新打开 MITM 页面");
  return submitFile<{ revision: string }>(
    ["config", "apply", "--revision", revision.value, "mitm"], payload,
  );
}
async function run(fn: () => Promise<void>) {
  busy.value = true;
  errorMessage.value = "";
  message.value = "";
  try {
    await fn();
  } catch (e) {
    errorMessage.value = e instanceof Error ? e.message : String(e);
  } finally {
    busy.value = false;
  }
}
let persisted = "";
let timer: ReturnType<typeof setTimeout> | undefined;
let queue: Promise<void> = Promise.resolve();

function flush() {
  clearTimeout(timer);
  queue = queue.catch(() => {}).then(async () => {
    if (!revision.value) return;
    const s = draft();
    const payload = JSON.stringify(s);
    if (payload === persisted) {
      saveError.value = "";
      return;
    }
    const saved = await applySettings(payload);
    revision.value = saved.revision;
    persisted = payload;
    message.value = "";
    saveError.value = "";
  });
  return queue;
}
function saveChanges() {
  void flush().catch((error: unknown) => {
    message.value = "";
    saveError.value = "未保存：" + (error instanceof SyntaxError
      ? "请补全接口的 JSON 响应" : error instanceof Error ? error.message : String(error));
  });
}
watch([site, rows], () => {
  if (!revision.value) return;
  clearTimeout(timer);
  timer = setTimeout(saveChanges, 450);
}, { deep: true, flush: "sync" });
let statusTimer: ReturnType<typeof setInterval> | undefined;
onBeforeUnmount(() => {
  clearInterval(statusTimer);
  if (revision.value) saveChanges();
  modelSubscriptions.forEach((subscription) => subscription.unsubscribe());
  unsubscribeActions();
  processor.processMessages([{ version: "v0.9", deleteSurface: { surfaceId } }]);
});

async function backup() {
  await flush();
  const data = await readSettings();
  const s = JSON.parse(data.content);
  const mitm: Site = {
    enabled: s.enabled,
    target_ip: s.target_ip || "192.2.0.1",
    car_probe: s.car_probe ?? false,
    voice_restore: s.voice_restore ?? false,
    voice_upstream: s.voice_upstream ?? "",
    certificate: s.certificate,
    private_key: s.private_key,
    routes: s.routes ?? [],
  };
  const path = await saveMitmBackup(
    JSON.stringify({ format: "netproxy-mitm", version: 1, mitm }, null, 2),
  );
  message.value = `备份已导出到 ${path}`;
}
async function importFile(e: Event) {
  const el = e.target as HTMLInputElement;
  const f = el.files?.[0];
  el.value = "";
  if (!f) return;
  await run(async () => {
    if (f.size > 262144) throw Error("备份超过 256 KiB");
    const text = await f.text();
    clearTimeout(timer);
    queue = queue.catch(() => {}).then(async () => {
      const result = importSite(text, draft());
      const saved = await applySettings(JSON.stringify(result.site));
      // A queued autosave must never write the pre-import form back to disk.
      fill(result.site);
      revision.value = saved.revision;
      persisted = JSON.stringify(draft());
      const current = await readSettings();
      showSaved(current);
      if (current.revision !== saved.revision) {
        throw Error("导入后配置已被其他操作修改，已显示当前保存的设置");
      }
      saveError.value = "";
      message.value = result.summary;
    });
    await queue;
  });
}
renderSurface();
onMounted(() => {
  void run(read);
  statusTimer = setInterval(() => { void refreshListenerStatus(); }, 3000);
});
</script>
<template>
  <section class="mitm-settings">
    <fieldset :disabled="busy">
      <A2UISurface :surface-id="surfaceId" />
      <input ref="fileInput" type="file" hidden @change="importFile" />
    </fieldset>
  </section>
</template>
<style scoped>
.mitm-settings { background: transparent; padding: 0; }
</style>
