import type { ExecResult } from './contract'

const marker = 'NETPROXY_BRIDGE_V1'
const quote = (value: string) => `'${value.replace(/'/g, `'"'"'`)}'`

// KernelSU 使用 javascript: URL 传递输出，百分号转义可能破坏回调脚本。
// 在经过桥接前编码两个输出流。
export function bridgeShell(command: string, tempTemplate: string): string {
  // KernelSU 的 shell 会在命令后追加采集退出码的语句，不能在外层 shell 执行 exit。
  return `(
umask 077
netproxy_dir=$(mktemp -d ${quote(tempTemplate)} 2>/dev/null) || exit 125
trap 'rm -rf "$netproxy_dir" >/dev/null 2>&1' EXIT
(
${command}
) >"$netproxy_dir/out" 2>"$netproxy_dir/err"
netproxy_status=$?
base64 <"$netproxy_dir/out" >"$netproxy_dir/out64" 2>/dev/null || exit 125
base64 <"$netproxy_dir/err" >"$netproxy_dir/err64" 2>/dev/null || exit 125
printf '${marker}\\nOUT:'
tr -d '\\r\\n' <"$netproxy_dir/out64" || exit 125
printf '\\nERR:'
tr -d '\\r\\n' <"$netproxy_dir/err64" || exit 125
printf '\\n'
exit "$netproxy_status"
)`
}

function decodeBase64(value: string): string {
  if (value.length % 4 !== 0 || !/^[A-Za-z0-9+/]*={0,2}$/.test(value)) throw Error('invalid base64')
  const bytes = Uint8Array.from(atob(value), character => character.charCodeAt(0))
  return new TextDecoder().decode(bytes)
}

export function decodeBridgeResult(result: ExecResult): ExecResult {
  try {
    const match = result.out.match(/^NETPROXY_BRIDGE_V1\nOUT:([A-Za-z0-9+/=]*)\nERR:([A-Za-z0-9+/=]*)\n?$/)
    if (!match || result.err) throw Error('invalid transport')
    return { out: decodeBase64(match[1]), err: decodeBase64(match[2]), code: result.code }
  } catch {
    return { out: '', err: '无法确认操作结果，请刷新状态后检查', code: result.code || 1 }
  }
}
