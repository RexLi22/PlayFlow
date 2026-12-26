import { ref, computed, watch, shallowRef } from 'vue'
import { api, reason } from './api'
import {
  locked,
  uid,
  readLocal,
  loggedIn,
  likeOverrides,
  likedGames,
  close,
  notify,
  fail,
  user,
  remember,
} from './state'
import { cursor, gameOf, mix, validateEntry, labels } from './model'
import type { Mode, Source, Ranking, Game, Detail, Page, Reply } from './model'

const paths = {
  latest: 'listLatest',
  following: 'listByFollowing',
  heat: 'listByPopularity',
  likes: 'listLikesCount',
}
export const mode = ref<Mode>('home'),
  ranking = ref<Ranking>('heat')
export const games = ref<Game[]>([]),
  index = ref(0),
  current = computed<Game | undefined>(() => games.value[index.value])
export const loading = ref(false),
  loadError = ref(''),
  more = ref(false),
  direction = ref(0)
export const entry = ref(''),
  launching = ref(false),
  replies = shallowRef<Reply[]>(),
  replyError = ref('')
export const detail = (id: number) => api<Detail>('/game/getDetail', { id })
export const works = (id: number) => api<Detail[]>('/game/listByAuthorID', { author_id: id })
export const isLiked = computed(
  () => current.value && (likeOverrides.get(current.value.id) ?? current.value.is_liked ?? false),
)
let generation = 0,
  launch = 0
let pages = new Map<Source, Page>(),
  sources: Source[] = []
export const likeBusy = ref(false)
export async function toggleLike() {
  const g = current.value
  if (!g || !loggedIn() || likeBusy.value) return
  const viewer = uid.value,
    before = isLiked.value
  likeBusy.value = true
  try {
    const { liked } = await api<{ liked: boolean }>(before ? '/like/unlike' : '/like/like', { game_id: g.id })
    if (uid.value !== viewer) return
    likeOverrides.set(g.id, liked)
    if (before !== liked) g.likes_count = Math.max(0, g.likes_count + (liked ? 1 : -1))
    if (!liked && mode.value === 'likes' && !entry.value && current.value === g) {
      games.value.splice(index.value, 1)
      index.value = Math.min(index.value, Math.max(0, games.value.length - 1))
    }
  } catch (e) {
    fail(e)
  } finally {
    likeBusy.value = false
  }
}
async function nextPage(ticket: number) {
  const active = sources.filter((s) => !pages.has(s) || pages.get(s)!.has_more)
  const results = await Promise.allSettled(
    active.map((s) =>
      api<Page>('/feed/' + paths[s], { limit: 12, ...(pages.has(s) ? cursor(s, pages.get(s)!) : {}) }),
    ),
  )
  if (ticket !== generation) return
  const groups: Game[][] = []
  results.forEach((r, i) => {
    if (r.status === 'fulfilled') {
      pages.set(active[i], r.value)
      groups.push(r.value.game_list || [])
    }
  })
  if (!groups.length && results[0]?.status === 'rejected') throw results[0].reason
  games.value.push(...mix(groups, games.value))
  more.value = sources.some((s) => pages.get(s)?.has_more)
}
async function append() {
  if (loading.value || !more.value) return
  const ticket = generation
  loading.value = true
  try {
    const before = games.value.length
    for (let n = 0; n < 4 && more.value && before === games.value.length && ticket === generation; n++)
      await nextPage(ticket)
  } catch (e) {
    if (ticket === generation) {
      if (!games.value.length) loadError.value = reason(e)
      else fail(e)
    }
  } finally {
    if (ticket === generation) loading.value = false
  }
}
export function exitGame() {
  launch++
  entry.value = ''
  launching.value = false
}
export async function navigate(key: Mode, id?: number) {
  if (['follow', 'likes', 'works'].includes(key) && !loggedIn()) return
  const ticket = ++generation
  close()
  exitGame()
  mode.value = key
  index.value = 0
  direction.value = 0
  games.value = []
  pages = new Map()
  loadError.value = ''
  loading.value = false
  if (location.hash && Number(location.hash.slice(6)) !== id)
    history.replaceState(null, '', location.pathname + location.search)
  sources =
    key === 'home'
      ? ['heat', 'latest']
      : key === 'new'
        ? ['latest']
        : key === 'hot'
          ? [ranking.value]
          : key === 'follow'
            ? ['following']
            : []
  more.value = !!sources.length
  if (!id && sources.length) return append()
  loading.value = true
  try {
    let list: Detail[]
    if (id && key === 'works') {
      list = await works(uid.value)
      if (!list.some((item) => item.id === id)) list.unshift(await detail(id))
    } else if (id) list = [await detail(id)]
    else if (key === 'recent') {
      const ids = readLocal<number[]>('recent', [])
      list = []
      for (let i = 0; i < ids.length && ticket === generation; i += 5) {
        const part = await Promise.allSettled(ids.slice(i, i + 5).map(detail))
        for (const result of part) if (result.status === 'fulfilled') list.push(result.value)
      }
      if (ids.length && !list.length) throw Error('最近玩过的游戏暂时无法加载')
    } else list = key === 'works' ? await works(uid.value) : await likedGames()
    if (ticket !== generation) return
    games.value = list.map(gameOf)
    if (id)
      index.value = Math.max(
        0,
        list.findIndex((item) => item.id === id),
      )
    if (uid.value && key !== 'likes') likedGames().catch(fail)
    if (id && sources.length) await nextPage(ticket)
  } catch (e) {
    if (ticket === generation) loadError.value = reason(e)
  } finally {
    if (ticket === generation) loading.value = false
  }
}
export function selectGame(id: number) {
  close()
  const i = games.value.findIndex((g) => g.id === id)
  if (i < 0) return navigate('home', id)
  exitGame()
  pick(i)
}
export function pick(i: number) {
  if (entry.value || i < 0 || i >= games.value.length) return
  if (location.hash && index.value !== i) history.replaceState(null, '', location.pathname + location.search)
  direction.value = Math.sign(i - index.value)
  index.value = i
  if (i >= games.value.length - 4 && more.value) append()
}
export async function step(delta: number) {
  if (entry.value || !current.value) return
  const last = index.value,
    ticket = generation
  if (delta > 0 && last === games.value.length - 1 && more.value) {
    await append()
    if (ticket !== generation || last !== index.value || (last === games.value.length - 1 && more.value))
      return
  }
  pick((index.value + delta + games.value.length) % games.value.length)
}
export async function start() {
  const g = current.value
  if (!g || launching.value) return
  const request = ++launch
  launching.value = true
  try {
    const result = await api<{ entry_url: string }>('/game/play', { game_id: g.id })
    if (launch !== request || current.value !== g) return
    const configured = document.querySelector<HTMLMetaElement>('meta[name="playflow-game-origin"]')?.content
    const origin = configured?.startsWith('http') ? configured : import.meta.env.VITE_GAME_ORIGIN || 'http://127.0.0.1:8081'
    entry.value = validateEntry(result.entry_url, origin)
    remember('recent', g.id)
    g.play_count = (g.play_count ?? 0) + 1
  } catch (e) {
    if (launch === request) fail(e)
  } finally {
    if (launch === request) launching.value = false
  }
}
let replyRequest = 0
export async function loadReplies() {
  const g = current.value,
    request = ++replyRequest
  replyError.value = ''
  if (!g) return
  try {
    const list = await api<Reply[]>('/comment/listAll', { game_id: g.id })
    if (current.value === g && request === replyRequest) replies.value = list.sort((a, b) => b.id - a.id)
  } catch (e) {
    if (current.value === g && request === replyRequest) replyError.value = reason(e)
  }
}
export function initFeed() {
  watch(current, (g, _, cleanup) => {
    replies.value = undefined
    replyError.value = ''
    document.title = (g?.title || labels[mode.value]) + ' · PlayFlow'
    if (!g) return
    if (launching.value) exitGame()
    const task = setTimeout(() => {
      loadReplies()
      user(g.author.id).catch(() => {})
      if (g.play_count === undefined)
        detail(g.id)
          .then((d) => {
            if (!entry.value) g.play_count = d.play_count
          })
          .catch(() => {})
    }, 160)
    cleanup(() => clearTimeout(task))
  })
  watch(uid, (id, previous) => {
    if (!id && previous && !locked.value) notify('已退出登录')
    close()
    navigate('home', current.value?.id)
  })
}
