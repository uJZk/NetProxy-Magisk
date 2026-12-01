import { test } from "node:test";
import assert from "node:assert/strict";
import { DraftChanges } from "../src/draft-changes.ts";

test("失败后的旧修改随其他字段一起成功保存后解除未保存状态", () => {
  const changes = new DraftChanges();
  changes.mark("target");
  const failed = changes.snapshot();
  assert.equal(changes.isCurrent("target", failed.get("target")), true);
  changes.mark("certificate");
  const saved = changes.snapshot();
  assert.deepEqual(changes.commit(saved), ["target", "certificate"]);
  assert.equal(changes.snapshot().size, 0);
});

test("在途保存完成不会清除同一字段的新编辑", () => {
  const changes = new DraftChanges();
  changes.mark("target");
  changes.mark("certificate");
  const previous = changes.snapshot();
  changes.mark("target");
  assert.deepEqual(changes.commit(previous), ["certificate"]);
  assert.equal(changes.isCurrent("target", previous.get("target")), false);
  assert.deepEqual([...changes.snapshot().keys()], ["target"]);
});

test("删除接口只失效被删除行，在途结果不会误归到其他行", () => {
  const changes = new DraftChanges();
  changes.mark("route-0-body");
  changes.mark("route-1-body");
  const pending = changes.snapshot();
  changes.forget("route-0-body");
  changes.mark("add-route");
  assert.equal(changes.isCurrent("route-0-body", pending.get("route-0-body")), false);
  assert.equal(changes.isCurrent("route-1-body", pending.get("route-1-body")), true);
  assert.deepEqual(changes.commit(pending), ["route-1-body"]);
  assert.deepEqual([...changes.snapshot().keys()], ["add-route"]);
});

test("待删除来源按提交版本结算，不覆盖其他接口的新编辑", () => {
  const changes = new DraftChanges();
  changes.mark("route-0-delete");
  changes.mark("route-1-body");
  const pending = changes.snapshot();
  changes.mark("route-1-body");
  assert.deepEqual(changes.commit(pending), ["route-0-delete"]);
  assert.deepEqual([...changes.snapshot().keys()], ["route-1-body"]);
});

test("删除失败恢复行后，可再次删除而不接受旧结果", () => {
  const changes = new DraftChanges();
  changes.mark("route-0-delete");
  const failed = changes.snapshot();
  changes.forget("route-0-delete");
  changes.mark("route-0-delete");
  assert.equal(changes.isCurrent("route-0-delete", failed.get("route-0-delete")), false);
  assert.deepEqual(changes.commit(failed), []);
  assert.deepEqual([...changes.snapshot().keys()], ["route-0-delete"]);
});
