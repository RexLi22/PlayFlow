import { shallowRef } from 'vue'
export interface Session {
  token: string
  refresh_token: string
  username: string
  account_id: number
}
const key = 'playflow.session'
function restored(): Session | null {
  try {
    return JSON.parse(sessionStorage.getItem(key) || 'null')
  } catch {
    return null
  }
}
export const session = shallowRef(restored())
export function setSession(value: Session | null) {
  session.value = value
  try {
    if (value) sessionStorage.setItem(key, JSON.stringify(value))
    else sessionStorage.removeItem(key)
  } catch {
    /* 隐私模式下只保留内存会话 */
  }
}
export class ApiError extends Error {
  status: number
  constructor(status: number, msg: string) {
    super(msg)
    this.status = status
  }
}
const messages: Record<string, string> = {
  'invalid username or password': '用户名或密码不正确',
  'username already exists': '该用户名已被使用',
  'unsuccessfully password changed': '原密码错误或新密码不符合要求',
  'game not found': '游戏不存在或已下架',
  'invalid account': '请输入有效的用户名和密码',
  'failed to login': '登录失败，请稍后重试',
  'internal server error': '服务暂时不可用，请稍后重试',
}
export function reason(error: unknown) {
  return error instanceof Error ? error.message : '操作失败，请重试'
}
async function decode<T>(response: Response): Promise<T> {
  const data = await response.json().catch(() => null)
  if (!response.ok || data === null) {
    const message = data?.error || data?.message
    throw new ApiError(
      response.status,
      response.status === 429
        ? '操作太频繁，请稍后再试'
        : messages[message] || message || '服务暂时不可用，请检查 API 和代理配置',
    )
  }
  return data
}
type Body = object | FormData | null
async function request(path: string, body: Body, token?: string, signal?: AbortSignal) {
  const multipart = body instanceof FormData
  const headers = new Headers()
  if (token) headers.set('Authorization', 'Bearer ' + token)
  if (!multipart && body !== null) headers.set('Content-Type', 'application/json')
  try {
    return await fetch('/api' + path, {
      method: body === null ? 'GET' : 'POST',
      headers,
      body: body === null ? undefined : multipart ? body : JSON.stringify(body),
      signal: signal ?? AbortSignal.timeout(multipart ? 120000 : 20000),
    })
  } catch (e) {
    if (signal?.aborted) throw e
    throw new Error('网络连接失败，请检查后端服务')
  }
}
// 只有同一会话的请求共享刷新操作。切换账号后，旧请求不使用新账号重试。
let renewing: Promise<void> | undefined
async function refresh(old: Session) {
  if (session.value !== old) return
  if (!renewing)
    renewing = (async () => {
      try {
        const next = await decode<Session>(
          await request('/account/refresh', { refresh_token: old.refresh_token }),
        )
        if (session.value === old) setSession(next)
      } catch (err) {
        if (err instanceof ApiError && err.status === 401 && session.value === old) {
          setSession(null)
          throw Error('登录已失效，请重新登录')
        }
        throw err
      }
    })().finally(() => (renewing = undefined))
  return renewing
}
export async function call(path: string, body: Body, signal?: AbortSignal) {
  const auth = path === '/account/login' || path === '/account/register'
  const old = auth ? null : session.value
  let res = await request(path, body, old?.token, signal)
  if (res.status === 401 && old) {
    await refresh(old)
    if (session.value?.refresh_token !== old.refresh_token) throw Error('登录状态已变更')
    res = await request(path, body, session.value.token, signal)
  }
  return res
}
export async function api<T = unknown>(path: string, body: Body = {}, signal?: AbortSignal) {
  return decode<T>(await call(path, body, signal))
}
export function fileBody(file: File) {
  const data = new FormData()
  data.append('file', file)
  return data
}
export function checkImage(file: File) {
  if (!/\.(png|webp|jpe?g)$/i.test(file.name) || file.size > 10 * 1024 ** 2 || !file.size)
    throw Error('请选择 10 MiB 以内的 JPG、PNG 或 WebP 图片')
}
export function checkPassword(password: string) {
  if (!password || new TextEncoder().encode(password).length > 72) throw Error('密码不能为空或超过 72 字节')
}
