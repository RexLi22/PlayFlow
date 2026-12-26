<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'
import Icon from './Icon.vue'
import Avatar from './Avatar.vue'
import Account from './Account.vue'
import Publish from './Publish.vue'
import { api, reason } from './api'
import {
  date,
  gameOf,
  num,
  media,
  splitTags,
  type Game,
  type Message,
  type Profile,
  type User,
  type Notice,
} from './model'
import {
  current as g,
  navigate,
  selectGame,
  games,
  ranking,
  works,
  replies,
  replyError,
  loadReplies,
} from './feed'
import {
  type Panel,
  close,
  open,
  uid,
  locked,
  me,
  user,
  users,
  logout,
  loggedIn,
  creators,
  followed,
  toggleFollow,
  notices,
  unread,
  loadNotices,
  remember,
  readLocal,
  notify,
} from './state'

const { view } = defineProps<{ view: { name: Panel; id: number; text: string } }>()
const { name, id, text } = view
const titles: Record<Panel, string> = {
  login: '欢迎来到 PlayFlow',
  edit: '编辑资料',
  password: '修改密码',
  profile: '个人主页',
  following: '关注列表',
  followers: '粉丝列表',
  inbox: '私信',
  chat: '私信',
  notifications: '通知',
  comments: '评论',
  share: '分享游戏',
  more: '更多',
  tag: '# ' + text,
  ranking: '热门游戏',
  versions: '版本管理',
  publish: '发布游戏',
  detail: '游戏详情',
}
const center = ['share', 'publish', 'login', 'edit', 'password'].includes(name)
const dialog = ref<HTMLElement>(),
  contentBox = ref<HTMLElement>(),
  urlField = ref<HTMLInputElement>()
const busy = ref(false),
  sending = ref(false),
  error = ref(''),
  content = ref('')
const list = ref<Game[]>([]),
  people = ref<User[]>([]),
  messages = ref<Message[]>([]),
  profile = ref<Profile>()
const shareLink = location.origin + location.pathname + '#game=' + g.value?.id
const title = computed(() =>
  name === 'comments'
    ? '评论 ' + (replies.value?.length ?? '')
    : name === 'chat'
      ? users[id]?.username || '私信'
      : titles[name],
)
const target = computed(() => profile.value?.account)
const active = () => dialog.value?.isConnected
let interval: number | undefined
let request = 0
async function load() {
  busy.value = true
  error.value = ''
  try {
    if (name === 'profile') {
      const [p, items] = await Promise.all([
        api<Profile>('/account/getProfile', { account_id: id }),
        works(id),
      ])
      profile.value = p
      users[id] = p.account
      list.value = items.map(gameOf)
    } else if (name === 'following') {
      people.value = (await api<{ creators: User[] }>('/social/getAllCreators', { follower_id: id })).creators
    } else if (name === 'followers') {
      people.value = (
        await api<{ followers: User[] }>('/social/getAllFollowers', { creator_id: id })
      ).followers
    } else if (name === 'inbox') {
      const recent = readLocal<number[]>('peers', [])
      const all = [...new Set([...recent, ...creators.value.map((u) => u.id)])]
      const found = await Promise.allSettled(all.map((i) => user(i)))
      people.value = found.flatMap((r) => (r.status === 'fulfilled' ? [r.value] : []))
    } else if (name === 'chat') {
      remember('peers', id)
      await Promise.all([user(id), chat(true)])
    } else if (name === 'notifications') {
      await loadNotices()
      for (const i of new Set(notices.value.map((n) => n.sender_id))) if (i) user(i).catch(() => {})
    } else if (name === 'tag') {
      list.value =
        (await api<{ game_list: Game[] }>('/feed/listByTag', { tag_name: text, limit: 30 })).game_list || []
    } else if (name === 'comments') {
      await loadReplies()
    } else if (name === 'edit') await user(uid.value)
  } catch (e) {
    error.value = reason(e)
  } finally {
    busy.value = false
  }
}
async function chat(force = false) {
  const n = ++request
  const data = await api<{ messages: Message[] }>('/message/list', { peer_id: id })
  if (n !== request || !active()) return
  const last = messages.value.at(-1)?.id
  messages.value = data.messages.reverse()
  if (force || messages.value.at(-1)?.id !== last) {
    await nextTick()
    if (contentBox.value) contentBox.value.scrollTop = contentBox.value.scrollHeight
  }
}
async function send() {
  const value = content.value.trim()
  if (!value || sending.value || !loggedIn()) return
  sending.value = true
  error.value = ''
  try {
    if (name === 'chat') {
      const msg = await api<Message>('/message/send', { to_id: id, content: value })
      content.value = ''
      if (!messages.value.some((m) => m.id === msg.id)) messages.value.push(msg)
      await nextTick()
      if (contentBox.value) contentBox.value.scrollTop = contentBox.value.scrollHeight
    } else {
      const previous = replies.value?.[0]?.id || 0
      await api('/comment/publish', { game_id: id, content: value })
      content.value = ''
      // 发布成功可能仅表示已入队，等待服务端生成真实评论 ID。
      for (const delay of [100, 400, 900, 1800]) {
        await new Promise((r) => setTimeout(r, delay))
        if (!active() || g.value?.id !== id) return
        await loadReplies()
        if (replies.value?.some((r) => r.id > previous && r.author_id === uid.value && r.content === value)) {
          contentBox.value?.scrollTo(0, 0)
          return
        }
      }
      notify('评论已提交，稍后可刷新查看')
    }
  } catch (e) {
    error.value = reason(e)
  } finally {
    sending.value = false
  }
}
async function profileFollow(person: User) {
  const before = followed(person.id)
  await toggleFollow(person)
  if (profile.value && before !== followed(person.id)) {
    profile.value.follower_count = Math.max(0, profile.value.follower_count + (before ? -1 : 1))
  }
}
async function remove(comment_id: number) {
  try {
    await api('/comment/delete', { comment_id })
    if (g.value?.id === id) {
      // 删除请求可能仅完成入队，立即移除本地行，避免立刻回读旧记录。
      replies.value = replies.value?.filter((reply) => reply.id !== comment_id)
      notify('评论已删除')
    }
  } catch (e) {
    error.value = reason(e)
  }
}
async function mark(item?: Notice) {
  try {
    await api('/notification/markRead', item ? { id: item.id } : {})
    if (item) {
      if (!item.is_read) unread.value = Math.max(0, unread.value - 1)
      item.is_read = true
    } else {
      notices.value.forEach((n) => (n.is_read = true))
      unread.value = 0
    }
  } catch (e) {
    error.value = reason(e)
  }
}
async function visit(item: Notice) {
  if (!item.is_read) await mark(item)
  if (['like', 'comment', 'mention'].includes(item.type) && item.target_id) selectGame(item.target_id)
  else open('profile', item.sender_id)
}
async function copy() {
  try {
    await navigator.clipboard.writeText(shareLink)
    notify('已复制游戏链接')
  } catch {
    urlField.value?.select()
    notify('请手动复制链接')
  }
}
function focusTrap(e: KeyboardEvent) {
  const els = dialog.value?.querySelectorAll<HTMLElement>(
    'button:not(:disabled),input:not(:disabled),textarea:not(:disabled)',
  )
  if (!els?.length) return
  const head = els[0],
    tail = els[els.length - 1]
  if (e.shiftKey && (document.activeElement === head || document.activeElement === dialog.value)) {
    e.preventDefault()
    tail.focus()
  } else if (!e.shiftKey && document.activeElement === tail) {
    e.preventDefault()
    head.focus()
  }
}
const previous = document.activeElement
onMounted(() => {
  dialog.value?.focus()
  load()
  if (name === 'chat')
    interval = window.setInterval(() => {
      if (!document.hidden && !sending.value) chat().catch(() => {})
    }, 5000)
})
onUnmounted(() => {
  clearInterval(interval)
  if (previous instanceof HTMLElement && previous.isConnected) previous.focus({ preventScroll: true })
})
function changeRanking(r: 'heat' | 'likes') {
  ranking.value = r
  navigate('hot')
}
</script>
<template>
  <div id="overlay" :class="{ center }" @click.self="close">
    <section
      id="panel"
      ref="dialog"
      role="dialog"
      aria-modal="true"
      aria-labelledby="panelTitle"
      tabindex="-1"
      @keydown.tab="focusTrap"
    >
      <div class="panelHead row between">
        <h2 class="cut" id="panelTitle">{{ title }}</h2>
        <button class="round" aria-label="关闭" :disabled="locked" @click="close">
          <Icon name="close" />
        </button>
      </div>
      <div class="panelBody" ref="contentBox">
        <p v-if="busy && name !== 'comments'" class="hint">正在加载…</p>
        <div v-else-if="error && !['comments', 'chat'].includes(name)" class="stack">
          <p class="error">{{ error }}</p>
          <button class="btn secondary" @click="load">重试</button>
        </div>
        <Account v-else-if="['edit', 'login', 'password'].includes(name)" :page="name" />
        <Publish v-else-if="name === 'publish' || name === 'versions'" :game-id="id" :name="text" />
        <template v-else-if="name === 'profile' && profile && target">
          <div class="profile">
            <Avatar :person="target" />
            <h2>{{ target.username }}</h2>
            <p v-if="target.bio">{{ target.bio }}</p>
            <div class="stats row">
              <div>
                <b>{{ num(profile.total_likes) }}</b
                >获赞
              </div>
              <button @click="loggedIn() && open('following', id)">
                <b>{{ num(profile.creator_count) }}</b
                >关注
              </button>
              <button @click="loggedIn() && open('followers', id)">
                <b>{{ num(profile.follower_count) }}</b
                >粉丝
              </button>
            </div>
            <div v-if="uid === id" class="row">
              <button class="btn secondary" @click="open('edit')">编辑资料</button>
              <button class="btn primary" @click="open('publish')">发布游戏</button>
            </div>
            <div v-else class="row">
              <button
                class="btn"
                :class="followed(id) ? 'secondary' : 'primary'"
                @click="profileFollow(target)"
              >
                {{ followed(id) ? '已关注' : '+ 关注' }}
              </button>
              <button class="btn secondary" @click="loggedIn() && open('chat', id)">私信</button>
            </div>
          </div>
          <div class="row between">
            <h3>作品 {{ profile.game_count }}</h3>
            <button v-if="uid === id" class="link" @click="open('more')">账号设置</button>
          </div>
        </template>
        <template v-else-if="name === 'comments'">
          <div class="row between">
            <small class="cut">{{ g?.title }}</small
            ><button class="link" @click="loadReplies">刷新</button>
          </div>
          <p v-if="replyError" class="error">{{ replyError }}</p>
          <p class="hint" v-else-if="!replies?.length">
            {{ replies ? '还没有评论，来聊聊游戏体验吧' : '评论加载中…' }}
          </p>
          <div class="entry" v-for="reply in replies" :key="reply.id">
            <button :title="reply.username" @click="open('profile', reply.author_id)">
              <Avatar :person="{ id: reply.author_id, username: reply.username }" />
            </button>
            <div>
              <div class="row between">
                <b class="cut">{{ reply.username }}</b
                ><button class="muted" v-if="uid === reply.author_id" @click="remove(reply.id)">删除</button>
              </div>
              <p>{{ reply.content }}</p>
              <small>{{ date(reply.created_at) }}</small>
            </div>
          </div>
        </template>
        <template v-else-if="name === 'chat'">
          <small>最近 50 条消息</small>
          <div class="entry" v-for="msg in messages" :key="msg.id">
            <Avatar :person="users[msg.from_id] || { id: msg.from_id, username: '我' }" />
            <div>
              <b>{{ msg.from_id === uid ? '我' : users[id]?.username }}</b>
              <p>{{ msg.content }}</p>
              <small>{{ date(msg.created_at) }}</small>
            </div>
          </div>
        </template>
        <template v-else-if="['inbox', 'followers', 'following'].includes(name)">
          <small v-if="name === 'inbox'">本机最近联系和已关注的创作者</small>
          <button
            v-for="p in people"
            :key="p.id"
            class="result"
            @click="open(name === 'inbox' ? 'chat' : 'profile', p.id)"
          >
            <Avatar :person="p" />
            <div>
              <b>{{ p.username }}</b
              ><small>{{ p.bio }}</small>
            </div>
            <Icon name="right" />
          </button>
          <p v-if="!people.length" class="hint">
            {{ name === 'inbox' ? '在创作者主页点击「私信」开始对话。' : '这里还没有用户' }}
          </p>
        </template>
        <template v-else-if="name === 'notifications'">
          <div class="row between">
            <small>{{ unread }} 条未读</small
            ><button :disabled="!unread" class="link" @click="mark()">全部已读</button>
          </div>
          <p v-if="!notices.length" class="hint">暂时没有通知</p>
          <button class="entry notice" v-for="n in notices" :key="n.id" @click="visit(n)">
            <Avatar :person="users[n.sender_id] || { id: n.sender_id, username: '玩' }" />
            <div>
              <p>{{ n.content }}</p>
              <small>{{ date(n.created_at) }}</small>
            </div>
            <i v-if="!n.is_read" />
          </button>
        </template>
        <div v-else-if="name === 'share' || name === 'detail'" class="stack">
          <img class="preview" :src="media(g?.cover_url)" referrerpolicy="no-referrer" alt="" />
          <h3>{{ g?.title }}</h3>
          <template v-if="name === 'share'">
            <input class="box" readonly ref="urlField" :value="shareLink" aria-label="游戏链接" />
            <button class="btn primary" @click="copy">复制链接</button>
          </template>
          <template v-else-if="g">
            <p>{{ g.description }}</p>
            <div class="chips wrap">
              <button v-for="tag in splitTags(g).tags" :key="tag" @click="open('tag', 0, tag)">
                #{{ tag }}
              </button>
            </div>
            <button v-if="g.author.id === uid" class="btn secondary" @click="open('versions', g.id, g.title)">
              版本管理
            </button>
          </template>
        </div>
        <div v-else-if="name === 'ranking'" class="row">
          <button
            v-for="r in ['heat', 'likes'] as const"
            :key="r"
            class="tab"
            :class="{ selected: ranking === r }"
            @click="changeRanking(r)"
          >
            {{ r === 'heat' ? '小时热榜' : '点赞榜' }}
          </button>
        </div>
        <div v-else-if="name === 'more'" class="stack">
          <h3>浏览快捷键</h3>
          <div
            v-for="pair in [
              ['切换游戏', '↑ ↓'],
              ['开始游戏', '空格'],
              ['全屏', 'F'],
              ['关闭面板', 'Esc'],
            ]"
            class="row between"
            :key="pair[0]"
          >
            {{ pair[0] }}<kbd>{{ pair[1] }}</kbd>
          </div>
          <button class="btn secondary" @click="navigate('recent')">最近玩过</button>
          <button class="btn secondary" @click="navigate('works')">我的作品</button>
          <template v-if="me && uid">
            <button class="btn secondary" @click="open('inbox')">私信</button>
            <button class="btn secondary" @click="open('edit')">编辑资料</button>
            <button class="btn secondary" @click="open('password')">修改密码</button>
            <button class="btn secondary danger" @click="logout">退出登录</button>
          </template>
          <button v-else class="btn primary" @click="open('login')">登录</button>
        </div>
        <template v-if="['profile', 'tag', 'ranking'].includes(name) && !busy && !error">
          <div class="row" v-for="item in name === 'ranking' ? games : list" :key="item.id">
            <button class="result" @click="selectGame(item.id)">
              <img :src="media(item.cover_url)" referrerpolicy="no-referrer" alt="" />
              <div>
                <b>{{ item.title }}</b
                ><small>@{{ item.author.username }} · {{ num(item.likes_count) }} 喜欢</small>
              </div>
            </button>
            <button v-if="uid === item.author.id" class="link" @click="open('versions', item.id, item.title)">
              版本管理
            </button>
          </div>
          <p class="hint" v-if="!list.length && name !== 'ranking'">还没有作品</p>
        </template>
      </div>
      <template v-if="name === 'comments' || name === 'chat'">
        <p v-if="error" class="error inline">{{ error }}</p>
        <form v-if="uid" class="formFoot" @submit.prevent="send">
          <input
            v-model="content"
            :disabled="sending"
            :placeholder="name === 'chat' ? '输入消息…' : '说说你的游戏体验…'"
            maxlength="500"
            required
          />
          <button class="btn primary" :disabled="!content.trim() || sending">
            {{ sending ? '发送中' : '发送' }}
          </button>
        </form>
        <div class="formFoot" v-else>
          <button class="btn primary" @click="open('login')">登录后参与评论</button>
        </div>
      </template>
    </section>
  </div>
</template>
