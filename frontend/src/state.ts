import { computed, ref, shallowRef, reactive, watch } from 'vue'
import { api, call, session, setSession, reason } from './api'
import type { User, Detail, Notice } from './model'

export type Panel =
  | 'login'
  | 'profile'
  | 'edit'
  | 'password'
  | 'publish'
  | 'versions'
  | 'notifications'
  | 'inbox'
  | 'chat'
  | 'comments'
  | 'share'
  | 'more'
  | 'following'
  | 'followers'
  | 'tag'
  | 'ranking'
  | 'detail'
export const panel = shallowRef<{ name: Panel; id: number; text: string }>()
export const locked = ref(false),
  toast = ref('')
let timer: number
export function notify(message: string) {
  toast.value = message
  clearTimeout(timer)
  timer = window.setTimeout(() => (toast.value = ''), 2800)
}
export function fail(error: unknown) {
  notify(reason(error))
}
export const uid = computed(() => session.value?.account_id || 0)
export function open(name: Panel, id = 0, text = '') {
  if (locked.value) return
  panel.value = { name, id, text }
}
export function close() {
  if (!locked.value) panel.value = undefined
}
export function loggedIn() {
  if (uid.value) return true
  open('login')
  return false
}
export const users = reactive<Record<number, User>>({})
export const me = computed(() => users[uid.value])
const lookups = new Map<number, Promise<User>>()
export function user(id: number, force = false): Promise<User> {
  if (users[id] && !force) return Promise.resolve(users[id])
  if (!lookups.has(id))
    lookups.set(
      id,
      api<User>('/account/findByID', { id })
        .then((u) => (users[id] = u))
        .finally(() => lookups.delete(id)),
    )
  return lookups.get(id)!
}
export const creators = ref<User[]>([]),
  unread = ref(0),
  notices = ref<Notice[]>([])
export const followed = (id: number) => creators.value.some((c) => c.id === id)
export const followingBusy = ref(false)
export async function toggleFollow(person: User) {
  if (!loggedIn() || followingBusy.value || person.id === uid.value) return
  const viewer = uid.value,
    remove = followed(person.id)
  followingBusy.value = true
  try {
    await api(remove ? '/social/unfollow' : '/social/follow', { creator_id: person.id })
    if (viewer !== uid.value) return
    creators.value = remove ? creators.value.filter((c) => c.id !== person.id) : [person, ...creators.value]
    notify(remove ? '已取消关注' : '已关注 ' + person.username)
  } catch (e) {
    fail(e)
  } finally {
    followingBusy.value = false
  }
}
export function readLocal<T>(name: string, fallback: T): T {
  try {
    return JSON.parse(localStorage.getItem('playflow.' + uid.value + '.' + name) || 'null') ?? fallback
  } catch {
    return fallback
  }
}
export function remember(name: string, id: number) {
  const ids = readLocal<number[]>(name, [])
  try {
    localStorage.setItem(
      'playflow.' + uid.value + '.' + name,
      JSON.stringify([id, ...ids.filter((i) => i !== id)].slice(0, 30)),
    )
  } catch {
    /* 存储不可用时仍允许游玩 */
  }
}
export const likeOverrides = reactive(new Map<number, boolean>())
export async function likedGames() {
  const viewer = uid.value
  const list = await api<Detail[]>('/like/listMyLikedGames')
  if (viewer === uid.value) for (const d of list) if (!likeOverrides.has(d.id)) likeOverrides.set(d.id, true)
  return list
}
export async function loadNotices() {
  const viewer = uid.value
  const response = await api<{ notifications: Notice[] }>('/notification/list')
  if (uid.value === viewer) notices.value = response.notifications
}
async function count(signal: AbortSignal) {
  const data = await api<{ count: number }>('/notification/unreadCount', {}, signal)
  if (!signal.aborted) unread.value = data.count
}
// 使用 Authorization 请求头订阅，避免把令牌写入 URL。
async function subscribe(signal: AbortSignal) {
  while (!signal.aborted) {
    try {
      const res = await call('/notification/stream', null, signal)
      if (!res.ok || !res.body) throw Error()
      const reader = res.body.pipeThrough(new TextDecoderStream()).getReader()
      let pending = ''
      while (!signal.aborted) {
        const { value, done } = await reader.read()
        if (done) break
        pending += value
        const frames = pending.split('\n\n')
        pending = frames.pop() || ''
        for (const frame of frames) {
          if (!frame.startsWith('data:')) continue
          const item: Notice = JSON.parse(frame.slice(5))
          if (!notices.value.some((n) => n.id === item.id)) {
            notices.value = [item, ...notices.value].slice(0, 50)
            unread.value++
          }
        }
      }
    } catch {
      if (signal.aborted) return
    }
    await new Promise((r) => setTimeout(r, 5000))
    if (!signal.aborted) await count(signal).catch(() => {})
  }
}
export function initAccount() {
  watch(
    uid,
    (id, _, cleanup) => {
      const controller = new AbortController()
      const signal = controller.signal
      creators.value = []
      unread.value = 0
      notices.value = []
      likeOverrides.clear()
      if (!id) return
      user(id, true).catch(fail)
      api<{ creators: User[] }>('/social/getAllCreators', {}, signal)
        .then((r) => {
          if (signal.aborted) return
          creators.value = r.creators
          for (const u of r.creators) users[u.id] = u
        })
        .catch((e) => {
          if (!signal.aborted) fail(e)
        })
      count(signal).catch(() => {})
      subscribe(signal)
      const check = () => {
        if (!document.hidden) count(signal).catch(() => {})
      }
      document.addEventListener('visibilitychange', check)
      cleanup(() => {
        controller.abort()
        document.removeEventListener('visibilitychange', check)
      })
    },
    { immediate: true },
  )
}
export async function logout() {
  try {
    await api('/account/logout')
    setSession(null)
    close()
  } catch (e) {
    fail(e)
  }
}
