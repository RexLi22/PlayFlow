export interface User {
  id: number
  username: string
  avatar_url?: string
  bio?: string
}
export interface Profile {
  account: User
  game_count: number
  total_likes: number
  follower_count: number
  creator_count: number
}
export interface Game {
  id: number
  title: string
  description?: string
  cover_url: string
  likes_count: number
  play_count?: number
  author: User
  is_liked?: boolean
  status?: string
}
export interface Detail extends Omit<Game, 'author'> {
  author_id: number
  username: string
}
export interface Reply {
  id: number
  author_id: number
  username: string
  content: string
  created_at: string
}
export interface Message {
  id: number
  from_id: number
  to_id: number
  content: string
  created_at: string
}
export interface Notice {
  id: number
  type: string
  sender_id: number
  target_id: number
  content: string
  created_at: string
  is_read: boolean
}
export interface Version {
  version_id: number
  version: number
  file_size: number
  created_at: string
  is_current: boolean
}

export const labels = {
  home: '推荐',
  hot: '热门',
  new: '最新',
  follow: '关注',
  likes: '我的喜欢',
  recent: '最近玩过',
  works: '我的作品',
}
export type Mode = keyof typeof labels
export type Ranking = 'heat' | 'likes'
export type Source = Ranking | 'latest' | 'following'
export interface Page {
  game_list: Game[] | null
  has_more: boolean
  next_time?: number
  next_id?: number
  next_likes_count_before?: number
  next_id_before?: number
  as_of?: number
  next_offset?: number
  next_latest_before?: string
  next_latest_id_before?: number
  next_latest_popularity?: number
}
export function cursor(source: Source, page: Page) {
  if (source === 'likes')
    return { likes_count_before: page.next_likes_count_before, id_before: page.next_id_before }
  if (source === 'heat')
    return {
      as_of: page.as_of,
      offset: page.next_offset,
      latest_before: page.next_latest_before,
      latest_id_before: page.next_latest_id_before,
      latest_popularity: page.next_latest_popularity,
    }
  return { latest_time: page.next_time, latest_id: page.next_id }
}
export function mix(groups: Game[][], existing: Game[] = []) {
  const seen = new Set(existing.map((g) => g.id))
  const out: Game[] = []
  for (let i = 0; i < Math.max(0, ...groups.map((items) => items.length)); i++) {
    for (const group of groups) {
      const item = group[i]
      if (item && !seen.has(item.id)) {
        seen.add(item.id)
        out.push(item)
      }
    }
  }
  return out
}
export function gameOf(d: Detail): Game {
  return { ...d, author: { id: d.author_id, username: d.username } }
}
export function splitTags(game: Game) {
  const re = /#([\p{L}\p{N}_]+)/gu
  const tags = [
    ...new Set(Array.from((game.title + ' ' + (game.description || '')).matchAll(re), (m) => m[1])),
  ]
  const title = game.title.replace(re, '').trim() || game.title
  return { title, description: game.description?.replace(re, '').trim(), tags }
}
export const num = (n: number) => (n >= 10000 ? (n / 10000).toFixed(1).replace(/\.0$/, '') + '万' : String(n))
export const date = (s: string) =>
  new Date(s).toLocaleString('zh-CN', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
export function media(raw?: string) {
  if (!raw) return ''
  try {
    const url = new URL(raw, location.origin)
    if (!['http:', 'https:'].includes(url.protocol)) return ''
    if (/^\/static\/(avatars|covers)\//.test(url.pathname)) return url.pathname
    return url.href
  } catch {
    return ''
  }
}
export function validateEntry(raw: string, origin: string) {
  const url = new URL(raw)
  if (
    url.origin !== origin ||
    !/^\/games\/releases\/[a-f0-9]{32}\/index\.html$/.test(url.pathname) ||
    !url.search
  )
    throw Error('游戏入口无效，请检查资源服务地址')
  return url.href
}
