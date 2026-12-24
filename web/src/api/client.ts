import axios from 'axios'

// 管理端 API client：会话凭据为 httpOnly Cookie（不使用 localStorage）。
// 同源请求由浏览器自动附带 Cookie，withCredentials 覆盖反向代理/跨源场景。
export const adminApi = axios.create({
  baseURL: '/api/admin',
  withCredentials: true,
})

// 认证 API：登录、注册、登出、会话恢复。
export const authApi = axios.create({
  baseURL: '/api/auth',
  withCredentials: true,
})

type UnauthorizedHandler = () => void
let unauthorizedHandler: UnauthorizedHandler | null = null

/** 由应用入口注入 401 处理器，避免 API 层直接依赖 router/store。 */
export function setUnauthorizedHandler(handler: UnauthorizedHandler | null): void {
  unauthorizedHandler = handler
}

adminApi.interceptors.response.use(
  (res) => res,
  (err) => {
    if (err.response?.status === 401) {
      unauthorizedHandler?.()
    }
    return Promise.reject(err)
  },
)
