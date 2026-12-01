<script setup lang="ts">
import { ref, watch, onBeforeUnmount, onMounted } from "vue";
import { A2UISurface, useMessageProcessor, useA2UIConfig } from "a2ui-vue";
import { command, saveMitmBackup, submitFile, type Config } from "./control";
import { importSite, type Site } from "./backup";
import { DraftChanges } from "./draft-changes";

const emit = defineEmits<{ (event: "page-error", message: string): void }>();
const site = ref<Site>({
  enabled: false,
  target_ip: "192.2.0.1",
  car_probe: false,
  certificate: "",
  private_key: "",
  routes: [],
});
const revision = ref(""),
  listenerStatus = ref(""),
  listenerError = ref(false),
  busy = ref(false);
const rows = ref<{ id: number; path: string; body: string; pendingDelete: boolean }[]>([]);
let nextRouteId = 0;
const processor = useMessageProcessor();
const surfaceId = "mitm";
processor.processMessages([{ version: "v0.9", createSurface: { surfaceId, catalogId: useA2UIConfig().catalogId } }]);
const model = processor.getSurface(surfaceId)!.dataModel;
const fileInput = ref<HTMLInputElement | null>(null);
let syncingModel = false;
let suppressAutosave = false;
let modelSubscriptions: Array<{ unsubscribe(): void }> = [];
const feedback: Record<string, string> = {};
const draftChanges = new DraftChanges();
let disposed = false;
function feedbackNode(key: string) {
  return { id: `${key}-feedback`, component: "Text", text: feedback[key] ?? "", variant: "caption" };
}
function setFeedback(key: string, text: string) {
  feedback[key] = text;
  if (!disposed) processor.processMessages([{ version: "v0.9", updateComponents: { surfaceId, components: [feedbackNode(key)] } }]);
}
function markEdited(key: string) {
  draftChanges.mark(key);
  setFeedback(key, "");
}
function clearDraftFeedback() {
  draftChanges.clear();
  for (const key of Object.keys(feedback)) {
    if (key !== "import" && key !== "export") delete feedback[key];
  }
}
function renderSurface() {
  if (!revision.value) {
    processor.processMessages([{ version: "v0.9", updateComponents: { surfaceId, components: [
      { id: "root", component: "Column", children: ["busy", "retry-read"] },
      { id: "busy", component: "Text", text: busy.value ? "正在处理，请稍候…" : "" },
      { id: "retry-read", component: "Button", child: "retry-read-text", action: { event: { name: "retry-read" } } },
      { id: "retry-read-text", component: "Text", text: "重试读取设置" },
    ] } }]);
    return;
  }
  const routeChildren = ["routes-heading", "routes-note"];
  const components: Array<{ id: string; component: string; [key: string]: unknown }> = [
    { id: "status-group", component: "Column", children: ["busy", "status"] },
    { id: "basic-group", component: "Column", children: ["enabled", "enabled-feedback", "target", "target-feedback", "certificate", "certificate-feedback", "private-key", "private-key-feedback"] },
    { id: "busy", component: "Text", text: busy.value ? "正在处理，请稍候…" : "" },
    { id: "status", component: "Text", text: listenerStatus.value },
    ...["enabled", "target", "certificate", "private-key", "car-probe", "add-route", "import", "export"].map(feedbackNode),
    { id: "enabled", component: "CheckBox", label: "服务", value: { path: "/enabled" } },
    { id: "target", component: "TextField", label: "目标 IPv4", value: { path: "/target_ip" } },
    { id: "certificate", component: "TextField", label: "证书链（PEM）", variant: "longText", value: { path: "/certificate" } },
    { id: "private-key", component: "TextField", label: "私钥（PEM）", variant: "longText", value: { path: "/private_key" } },
    { id: "routes-heading", component: "Text", text: "自定义接口", variant: "h3" },
    { id: "routes-note", component: "Text", text: rows.value.length ? "为 HTTPS 请求设置 JSON 响应。" : "尚未添加接口。" },
  ];
  rows.value.forEach((row, i) => {
    const path = `route-${row.id}`;
    routeChildren.push(`${path}-group`);
    components.push(
      { id: `${path}-group`, component: "Column", children: row.pendingDelete
        ? [`${path}-pending`, `${path}-delete`, `${path}-delete-feedback`]
        : [`${path}-path`, `${path}-path-feedback`, `${path}-body`, `${path}-body-feedback`, `${path}-delete`, `${path}-delete-feedback`] },
      { id: `${path}-pending`, component: "Text", text: `接口：${row.path || "（未填写路径）"}` },
      { id: `${path}-path`, component: "TextField", label: "路径", value: { path: `/routes/${i}/path` } },
      { id: `${path}-body`, component: "TextField", label: "JSON 响应", variant: "longText", value: { path: `/routes/${i}/body` } },
      { id: `${path}-delete`, component: "Button", child: `${path}-delete-text`, disabled: row.pendingDelete, action: { event: { name: "delete-route", context: { id: row.id } } } },
      { id: `${path}-delete-text`, component: "Text", text: "删除接口" },
      feedbackNode(`${path}-path`), feedbackNode(`${path}-body`), feedbackNode(`${path}-delete`),
    );
  });
  if (rows.value.length < 8) routeChildren.push("add-route");
  routeChildren.push("add-route-feedback");
  components.push(
    { id: "routes-group", component: "Column", children: routeChildren },
    { id: "car-group", component: "Column", children: ["car-heading", "car-probe", "car-probe-feedback"] },
    { id: "backup-group", component: "Column", children: ["backup-heading", "backup-note", "import", "import-feedback", "export", "export-feedback"] },
    { id: "add-route", component: "Button", child: "add-route-text", action: { event: { name: "add-route" } } },
    { id: "add-route-text", component: "Text", text: "添加接口" },
    { id: "car-heading", component: "Text", text: "车机", variant: "h3" },
    { id: "car-probe", component: "CheckBox", label: "强制检测为联网", value: { path: "/car_probe" } },
    { id: "backup-heading", component: "Text", text: "备份", variant: "h3" },
    { id: "backup-note", component: "Text", text: "备份包含证书和私钥，请妥善保管。" },
    { id: "import", component: "Button", child: "import-text", action: { event: { name: "import" } } },
    { id: "import-text", component: "Text", text: "导入备份" },
    { id: "export", component: "Button", child: "export-text", action: { event: { name: "export" } } },
    { id: "export-text", component: "Text", text: "导出备份" },
    { id: "root", component: "Column", children: ["status-group", "basic-group", "routes-group", "car-group", "backup-group"] },
  );
  processor.processMessages([{ version: "v0.9", updateComponents: { surfaceId, components } }]);
}
function syncModel(s: Site) {
  modelSubscriptions.forEach((subscription) => subscription.unsubscribe());
  syncingModel = true;
  try {
    processor.processMessages([{ version: "v0.9", updateDataModel: { surfaceId, path: "/", value: {
      enabled: s.enabled, target_ip: s.target_ip, certificate: s.certificate, private_key: s.private_key,
      car_probe: s.car_probe ?? false, routes: rows.value.map(({ path, body }) => ({ path, body })),
    } } }]);
  } finally { syncingModel = false; }
  const bind = <T,>(path: string, apply: (value: T) => void) => model.subscribe<T>(path, (value) => {
    if (!syncingModel && revision.value && value !== undefined) apply(value);
  });
  modelSubscriptions = [
    bind<boolean>("/enabled", (v) => { if (v !== site.value.enabled) { markEdited("enabled"); site.value.enabled = v; } }),
    bind<string>("/target_ip", (v) => { if (v !== site.value.target_ip) { markEdited("target"); site.value.target_ip = v; } }),
    bind<string>("/certificate", (v) => { if (v !== site.value.certificate) { markEdited("certificate"); site.value.certificate = v; } }),
    bind<string>("/private_key", (v) => { if (v !== site.value.private_key) { markEdited("private-key"); site.value.private_key = v; } }),
    bind<boolean>("/car_probe", (v) => { if (v !== (site.value.car_probe ?? false)) { markEdited("car-probe"); site.value.car_probe = v; } }),
    ...rows.value.flatMap((row, i) => [
      bind<string>(`/routes/${i}/path`, (v) => { const target = rows.value.find(item => item.id === row.id); if (target && target.path !== v) { markEdited(`route-${row.id}-path`); target.path = v; } }),
      bind<string>(`/routes/${i}/body`, (v) => { const target = rows.value.find(item => item.id === row.id); if (target && target.body !== v) { markEdited(`route-${row.id}-body`); target.body = v; } }),
    ]),
  ];
}
const unsubscribeActions = processor.onEvent(({ message: event, resolve }) => {
  if (event.action.surfaceId !== surfaceId) return;
  if (busy.value) { resolve([]); return; }
  switch (event.action.name) {
    case "retry-read": void run(read); break;
    case "add-route":
      if (rows.value.length < 8) { markEdited("add-route"); rows.value.push({ id: nextRouteId++, path: "", body: "{}", pendingDelete: false }); }
      syncModel(site.value); renderSurface(); break;
    case "delete-route": {
      const id = Number(event.action.context.id);
      const index = rows.value.findIndex(row => row.id === id);
      if (Number.isInteger(index) && index >= 0 && !rows.value[index].pendingDelete) {
        const key = `route-${id}-delete`;
        markEdited(key);
        rows.value[index].pendingDelete = true;
        setFeedback(key, "正在删除…");
      }
      syncModel(site.value); renderSurface(); break;
    }
    case "import": fileInput.value?.click(); break;
    case "export": void run(backup, "export"); break;
  }
  resolve([]);
});
watch([busy, listenerStatus], () => {
  processor.processMessages([{ version: "v0.9", updateComponents: { surfaceId, components: [
    { id: "busy", component: "Text", text: busy.value ? "正在处理，请稍候…" : "" },
    { id: "status", component: "Text", text: listenerStatus.value },
  ] } }]);
});
watch(revision, renderSurface);

function fill(s: Site) {
  site.value = s;
  rows.value = (s.routes ?? []).map((r) => ({
    id: nextRouteId++,
    path: r.path,
    body: JSON.stringify(r.json, null, 2),
    pendingDelete: false,
  }));
  syncModel(s);
  renderSurface();
}
class DraftFieldError extends Error {
  constructor(readonly field: string, message: string) { super(message); }
}
function draft(): Site {
  return {
    enabled: site.value.enabled,
    target_ip: site.value.target_ip,
    car_probe: site.value.car_probe ?? false,
    certificate: site.value.certificate,
    private_key: site.value.private_key,
    routes: rows.value.filter(r => !r.pendingDelete).map((r) => {
      try { return { path: r.path, json: JSON.parse(r.body) }; }
      catch { throw new DraftFieldError(`route-${r.id}-body`, "请补全接口的 JSON 响应"); }
    }),
  };
}
function showSaved(data: Config) {
  const s = JSON.parse(data.content);
  fill({
    enabled: s.enabled,
    target_ip: s.target_ip || "192.2.0.1",
    car_probe: s.car_probe ?? false,
    certificate: s.certificate,
    private_key: s.private_key,
    routes: s.routes ?? [],
  });
  persisted = JSON.stringify(draft());
  revision.value = data.revision;
  showStatus(data.status);
}
function showStatus(raw: string) {
  const status = JSON.parse(raw) as { state?: string; message?: string };
  listenerError.value = status.state === "error";
  listenerStatus.value = status.state === "stopped" ? "服务已停止"
    : status.state === "unknown" ? "服务状态暂不可用"
      : status.message || "服务状态暂不可用";
}
let statusReading = false;
async function refreshListenerStatus() {
  if (statusReading || !revision.value) return;
  statusReading = true;
  try {
    const data = await command<Config>("config", "read", "mitm");
    showStatus(data.status);
  } catch {
    listenerStatus.value = "服务状态暂不可用";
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
async function run(fn: () => Promise<void>, key?: string) {
  busy.value = true;
  if (key) setFeedback(key, "");
  else emit("page-error", "");
  try {
    await fn();
  } catch (e) {
    const error = e instanceof Error ? e.message : String(e);
    if (key) setFeedback(key, `操作失败：${error}`);
    else emit("page-error", error);
  } finally {
    busy.value = false;
  }
}
let persisted = "";
let timer: ReturnType<typeof setTimeout> | undefined;
let queue: Promise<void> = Promise.resolve();

function settleSavedChanges(changes: Map<string, number>) {
  let removed = false;
  for (const key of draftChanges.commit(changes)) {
    const match = /^route-(\d+)-delete$/.exec(key);
    if (!match) { setFeedback(key, ""); continue; }
    const id = Number(match[1]);
    const index = rows.value.findIndex(row => row.id === id && row.pendingDelete);
    if (index < 0) continue;
    for (const field of [`route-${id}-path`, `route-${id}-body`]) {
      draftChanges.forget(field);
      delete feedback[field];
    }
    delete feedback[key];
    suppressAutosave = true;
    try { rows.value.splice(index, 1); } finally { suppressAutosave = false; }
    removed = true;
  }
  if (removed && !disposed) { syncModel(site.value); renderSurface(); }
}

function restoreFailedDeletions(changes: Map<string, number>, reason: string) {
  let restored = false;
  for (const [key, version] of changes) {
    const match = /^route-(\d+)-delete$/.exec(key);
    if (!match || !draftChanges.isCurrent(key, version)) continue;
    const row = rows.value.find(item => item.id === Number(match[1]) && item.pendingDelete);
    if (!row) continue;
    draftChanges.forget(key);
    suppressAutosave = true;
    try { row.pendingDelete = false; } finally { suppressAutosave = false; }
    setFeedback(key, `未保存：${reason}`);
    restored = true;
  }
  if (restored && !disposed) { syncModel(site.value); renderSurface(); }
}

function flush() {
  clearTimeout(timer);
  queue = queue.catch(() => {}).then(async () => {
    if (!revision.value) return;
    const changes = draftChanges.snapshot();
    try {
      const payload = JSON.stringify(draft());
      if (payload !== persisted) {
        const saved = await applySettings(payload);
        revision.value = saved.revision;
        persisted = payload;
      }
      settleSavedChanges(changes);
    } catch (error) {
      const reason = error instanceof Error ? error.message : String(error);
      restoreFailedDeletions(changes, reason);
      if (error instanceof DraftFieldError) {
        setFeedback(error.field, `未保存：${reason}`);
        for (const [key, version] of changes) {
          if (key !== error.field && draftChanges.isCurrent(key, version)) setFeedback(key, `未保存：${reason}`);
        }
      } else if (changes.size) {
        for (const [key, version] of changes) if (draftChanges.isCurrent(key, version)) setFeedback(key, `未保存：${reason}`);
      } else {
        emit("page-error", `未保存：${reason}`);
      }
      throw error;
    }
  });
  return queue;
}
function saveChanges() {
  void flush().catch(() => {});
}
watch([site, rows], () => {
  if (!revision.value || suppressAutosave) return;
  clearTimeout(timer);
  timer = setTimeout(saveChanges, 450);
}, { deep: true, flush: "sync" });
let statusTimer: ReturnType<typeof setInterval> | undefined;
onBeforeUnmount(() => {
  clearInterval(statusTimer);
  if (revision.value) saveChanges();
  modelSubscriptions.forEach((subscription) => subscription.unsubscribe());
  unsubscribeActions();
  disposed = true;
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
    certificate: s.certificate,
    private_key: s.private_key,
    routes: s.routes ?? [],
  };
  const path = await saveMitmBackup(
    JSON.stringify({ format: "netproxy-mitm", version: 1, mitm }, null, 2),
  );
  setFeedback("export", `备份已导出到 ${path}`);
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
      clearDraftFeedback();
      fill(result.site);
      revision.value = saved.revision;
      persisted = JSON.stringify(draft());
      const current = await readSettings();
      showSaved(current);
      if (current.revision !== saved.revision) {
        throw Error("导入后配置已被其他操作修改，已显示当前保存的设置");
      }
      setFeedback("import", result.summary);
    });
    await queue;
  }, "import");
}
renderSurface();
onMounted(() => {
  void run(read);
  statusTimer = setInterval(() => { void refreshListenerStatus(); }, 3000);
});
</script>
<template>
  <section class="app-panel mitm-settings">
    <fieldset :disabled="busy">
      <A2UISurface :surface-id="surfaceId" />
      <input ref="fileInput" type="file" hidden @change="importFile" />
    </fieldset>
  </section>
</template>
<style scoped>
/* 根列的一级分组依次为状态、基本设置、接口、车机和备份。 */
.mitm-settings :deep(a2ui-surface > a2ui-column > section > a2ui-column:not(:first-child)) {
  padding-top: 24px;
  border-top: 1px solid rgba(var(--v-theme-on-surface), 0.12);
}
/* 每个接口独立成组，便于区分路径、响应和删除操作。 */
.mitm-settings :deep(a2ui-surface > a2ui-column > section > a2ui-column:nth-child(3) > section > a2ui-column) {
  box-sizing: border-box;
  padding: 16px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.12);
  border-radius: 16px;
  background: rgba(var(--v-theme-on-surface), 0.03);
}
</style>
