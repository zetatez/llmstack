import { ref } from 'vue'
import { gatewayApi, settingsApi } from '../api'

const STORAGE_KEY = 'llmstack_gateway_endpoint'

function isLoopback(url: string): boolean {
  try {
    const host = new URL(url).hostname.toLowerCase()
    return host === 'localhost' || host === '127.0.0.1' || host === '::1' || host === '[::1]'
  } catch {
    return false
  }
}

function readSaved(): string {
  try {
    return localStorage.getItem(STORAGE_KEY) || ''
  } catch {
    return ''
  }
}

function save(url: string) {
  try {
    localStorage.setItem(STORAGE_KEY, url)
  } catch { /* ignore private mode / storage denied */ }
}

/**
 * Public origin for shareable links (e.g. invite links): keep the current
 * non-loopback origin (IP or domain), and prefer a LAN IP from gateway
 * endpoints when the console is opened via localhost / 127.0.0.1.
 */
export function publicOrigin(endpoints: string[] = []): string {
  const origin = window.location.origin
  if (!isLoopback(origin)) return origin
  for (const ep of endpoints) {
    try {
      const candidate = new URL(ep).origin
      if (!isLoopback(candidate)) return candidate
    } catch { /* ignore malformed endpoint */ }
  }
  return origin
}

/**
 * 网关 Base URL：优先保留用户已选地址；默认保留当前访问 IP / 域名，
 * 通过 localhost 访问时优先展示本机局域网 IP，避免只给出 127.0.0.1。
 */
export function useGatewayEndpoint() {
  const endpoint = ref('')
  const endpoints = ref<string[]>([])

  async function loadGatewayEndpoint() {
    let list: string[] = []
    try {
      const res = await gatewayApi.endpoints()
      list = (res || []).filter(Boolean)
    } catch { /* fall through to origin fallback */ }

    if (!list.length) {
      let prefixPath = '/'
      try {
        const items = await settingsApi.get()
        prefixPath = items.find((i) => i.key === 'gateway_prefix')?.val || '/'
      } catch { /* use default prefix */ }
      const prefix = prefixPath === '/' ? '' : prefixPath.replace(/\/$/, '')
      list = [`${window.location.origin}${prefix}/v1`]
    }

    // 去重并保持后端顺序
    const seen = new Set<string>()
    list = list.filter((u) => (seen.has(u) ? false : (seen.add(u), true)))
    endpoints.value = list

    const saved = readSaved()
    if (saved && list.includes(saved) && (!isLoopback(saved) || !list.some((u) => !isLoopback(u)))) {
      endpoint.value = saved
      return
    }
    const origin = window.location.origin
    const current = list.find((u) => u.startsWith(`${origin}/`) || u === origin)
    if (current && !isLoopback(current)) {
      endpoint.value = current
    } else {
      endpoint.value = list.find((u) => !isLoopback(u)) || current || list[0] || ''
    }
  }

  function selectEndpoint(url: string) {
    if (!url) return
    endpoint.value = url
    save(url)
  }

  return { endpoint, endpoints, loadGatewayEndpoint, selectEndpoint }
}
