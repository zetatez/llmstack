import { ref } from 'vue'

async function fallbackCopy(text: string): Promise<boolean> {
  try {
    const ta = document.createElement('textarea')
    ta.value = text
    ta.setAttribute('readonly', '')
    ta.style.position = 'fixed'
    ta.style.top = '0'
    ta.style.left = '-9999px'
    document.body.appendChild(ta)
    ta.focus()
    ta.select()
    ta.setSelectionRange(0, text.length)
    const ok = document.execCommand('copy')
    document.body.removeChild(ta)
    return ok
  } catch {
    return false
  }
}

/** 复制文本；非安全上下文（如局域网 HTTP）下自动回退到 execCommand。 */
export async function copyText(text: string): Promise<boolean> {
  if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
    try {
      await navigator.clipboard.writeText(text)
      return true
    } catch { /* fall back to legacy copy */ }
  }
  return fallbackCopy(text)
}

/** 复制并短暂显示“copied”状态，避免只有 Toast 反馈。 */
export function useCopy() {
  const copied = ref('')
  async function copy(text: string, key: string): Promise<boolean> {
    const ok = await copyText(text)
    if (!ok) return false
    copied.value = key
    setTimeout(() => {
      if (copied.value === key) copied.value = ''
    }, 1200)
    return true
  }
  return { copied, copy }
}
