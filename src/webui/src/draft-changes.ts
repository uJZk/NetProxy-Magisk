// 记录尚未成功保存的字段及版本，避免异步结果覆盖后续编辑。
export class DraftChanges {
  private versions = new Map<string, number>();
  private dirty = new Set<string>();

  mark(key: string) {
    this.versions.set(key, (this.versions.get(key) ?? 0) + 1);
    this.dirty.add(key);
  }

  snapshot(): Map<string, number> {
    return new Map([...this.dirty].map(key => [key, this.versions.get(key)!]));
  }

  isCurrent(key: string, version: number): boolean {
    return this.dirty.has(key) && this.versions.get(key) === version;
  }

  commit(snapshot: Map<string, number>): string[] {
    const saved: string[] = [];
    for (const [key, version] of snapshot) {
      if (this.isCurrent(key, version)) {
        this.dirty.delete(key);
        saved.push(key);
      }
    }
    return saved;
  }

  forget(key: string) {
    this.versions.set(key, (this.versions.get(key) ?? 0) + 1);
    this.dirty.delete(key);
  }

  clear() {
    for (const key of this.dirty) this.forget(key);
  }
}
