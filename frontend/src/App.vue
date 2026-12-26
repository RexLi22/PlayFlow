<script setup lang="ts">
import { computed, ref, onMounted, onUnmounted, watch } from 'vue'
import Icon from './Icon.vue'
import Avatar from './Avatar.vue'
import Panels from './Panels.vue'
import { api, session } from './api'
import {
  creators,
  initAccount,
  me,
  uid,
  users,
  unread,
  followed,
  toggleFollow,
  open,
  close,
  panel,
  toast,
  fail,
  loggedIn,
} from './state'
import { labels, type Mode, media, num, splitTags } from './model'
import {
  initFeed,
  current as g,
  mode,
  ranking,
  games,
  index,
  loading,
  loadError,
  more,
  direction,
  step,
  pick,
  navigate,
  entry,
  start,
  exitGame,
  launching,
  likeBusy,
  isLiked,
  toggleLike,
  replies,
} from './feed'

const nav: Record<Mode, string> = {
  home: 'home',
  hot: 'hot',
  new: 'latest',
  follow: 'users',
  likes: 'love',
  recent: 'recent',
  works: 'game',
}
const empty = {
  home: '还没有发布的游戏',
  new: '还没有新游戏',
  hot: '榜单暂时为空',
  likes: '还没有喜欢的游戏',
  recent: '还没有玩过的游戏',
  works: '还没有发布作品',
  follow: '关注的创作者还没有新作品',
}
const main = ref<HTMLElement>(),
  frame = ref<HTMLIFrameElement>()
const wide = ref(false),
  badCover = ref(false),
  starting = ref(true)
const info = computed(() => g.value && splitTags(g.value))
const author = computed(() => g.value && (users[g.value.author.id] || g.value.author))
const first = computed(() => Math.max(0, Math.min(index.value - 2, games.value.length - 5)))
const thumbs = computed(() => games.value.slice(first.value, first.value + 5))
const canStep = computed(() => more.value || games.value.length > 1)
const guest = computed(() => ({ id: uid.value, username: session.value?.username || '玩' }))
const playerReady = ref(false)
watch(entry, () => (playerReady.value = false))
watch(g, () => (badCover.value = false))
function publish() {
  if (loggedIn()) open('publish')
}
function fullscreen() {
  wide.value = !!document.fullscreenElement
}
async function expand() {
  if (document.fullscreenElement) return document.exitFullscreen()
  if (wide.value) {
    wide.value = false
    return
  }
  try {
    await main.value?.requestFullscreen()
  } catch {
    wide.value = true
  }
}
watch(wide, (value) => document.body.classList.toggle('wide', value))
let scrollAt = 0,
  distance = 0,
  touchY = 0
function wheel(e: WheelEvent) {
  if (entry.value || panel.value || e.ctrlKey || Math.abs(e.deltaX) > Math.abs(e.deltaY)) return
  e.preventDefault()
  const now = performance.now()
  if (now - scrollAt < 480) return
  distance += e.deltaY * (e.deltaMode ? 24 : 1)
  if (Math.abs(distance) > 35) {
    step(Math.sign(distance))
    distance = 0
    scrollAt = now
  }
}
function swipe(e: TouchEvent) {
  if (entry.value || panel.value) return
  const delta = touchY - e.changedTouches[0].clientY
  if (Math.abs(delta) > 52) step(Math.sign(delta))
}
function keys(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    if (panel.value) close()
    else if (entry.value) exitGame()
    else if (wide.value) expand()
    return
  }
  if (panel.value || entry.value || e.repeat || e.ctrlKey || e.metaKey || e.altKey) return
  if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
    e.preventDefault()
    step(e.key === 'ArrowDown' ? 1 : -1)
  }
  if (e.key.toLowerCase() === 'f') expand()
  if (e.code === 'Space' && g.value) {
    e.preventDefault()
    start()
  }
}
function hash() {
  const id = Number(location.hash.match(/^#game=(\d+)$/)?.[1])
  navigate('home', Number.isSafeInteger(id) && id > 0 ? id : undefined)
}
initAccount()
initFeed()
onMounted(async () => {
  window.addEventListener('keydown', keys)
  window.addEventListener('hashchange', hash)
  document.addEventListener('fullscreenchange', fullscreen)
  if (uid.value)
    try {
      await api('/account/me', null)
    } catch (error) {
      fail(error)
    }
  starting.value = false
  hash()
})
onUnmounted(() => {
  window.removeEventListener('keydown', keys)
  window.removeEventListener('hashchange', hash)
  document.removeEventListener('fullscreenchange', fullscreen)
})
function onLoad() {
  playerReady.value = true
  if (!panel.value) frame.value?.focus()
}
function restart() {
  exitGame()
  start()
}
</script>
<template>
  <header class="topbar" :inert="!!panel || wide">
    <button class="brand" aria-label="PlayFlow 首页" @click="navigate('home')">
      <img src="/playflow.svg" alt="" /><span>PlayFlow</span>
    </button>
    <div class="row tools">
      <button class="btn secondary publish" aria-label="发布游戏" @click="publish">
        <Icon name="upload" /><span>发布游戏</span>
      </button>
      <button class="round inbox" title="私信" @click="loggedIn() && open('inbox')">
        <Icon name="mail" />
      </button>
      <button
        class="round"
        :class="{ dot: unread }"
        :title="unread ? '通知 · ' + unread + ' 条未读' : '通知'"
        @click="loggedIn() && open('notifications')"
      >
        <Icon name="bell" />
      </button>
      <button v-if="uid" class="round account" aria-label="个人主页" title="个人主页" @click="open('profile', uid)">
        <Avatar :person="me || guest" />
      </button>
      <button v-else class="btn primary login" @click="open('login')">登录</button>
    </div>
  </header>
  <aside :inert="!!panel || wide">
    <nav class="navGroup">
      <template v-for="(ico, key) in nav" :key="key">
        <div v-if="key === 'likes'" class="divider" />
        <button
          class="navItem"
          :class="{ on: key === mode, desktopNav: key === 'works' || key === 'recent' }"
          :aria-current="key === mode ? 'page' : undefined"
          :title="labels[key]"
          @click="navigate(key)"
        >
          <Icon :name="ico" /><span>{{ labels[key] }}</span>
        </button>
      </template>
    </nav>
    <div id="people">
      <div class="divider" />
      <button class="groupLabel row between" @click="loggedIn() && open('following', uid)">
        关注的创作者<Icon name="right" />
      </button>
      <button
        v-for="p in creators.slice(0, 4)"
        :key="p.id"
        class="person"
        :title="p.username"
        @click="open('profile', p.id)"
      >
        <Avatar :person="p" /><span class="cut">{{ p.username }}</span>
      </button>
      <button v-if="!creators.length" class="sideHint" @click="uid ? navigate('home') : open('login')">
        {{ uid ? '去发现创作者' : '登录查看关注动态' }}
      </button>
    </div>
    <div class="more">
      <button class="navItem" title="更多" @click="open('more')">
        <Icon name="menu" /><span>更多</span>
      </button>
    </div>
  </aside>
  <main ref="main" :class="{ inGame: entry }" @wheel="wheel">
    <section
      id="stage"
      :inert="!!panel"
      aria-label="游戏展示"
      @touchstart.passive="touchY = $event.touches[0].clientY"
      @touchend="swipe"
    >
      <div v-if="!g" class="empty">
        <Icon :name="nav[mode]" />
        <h2>{{ starting || loading ? '加载中…' : loadError || empty[mode] }}</h2>
        <div v-if="!starting && !loading" class="row">
          <button class="btn secondary" @click="navigate(mode)">重新加载</button>
          <button
            v-if="mode === 'works' || mode === 'home' || mode === 'new'"
            class="btn primary"
            @click="publish"
          >
            发布游戏
          </button>
          <button v-else-if="mode === 'hot'" class="btn primary" @click="open('ranking')">切换榜单</button>
          <button v-else class="btn primary" @click="navigate('home')">去看推荐</button>
        </div>
      </div>
      <div v-else-if="entry" class="playing">
        <div v-if="!playerReady" class="muted">正在加载游戏…</div>
        <iframe
          ref="frame"
          :src="entry"
          :title="g.title"
          sandbox="allow-scripts allow-pointer-lock"
          referrerpolicy="no-referrer"
          @load="onLoad"
        ></iframe>
        <div class="playerTools">
          <button class="btn glass" @click="exitGame">退出游戏</button>
          <button
            class="round glass"
            title="重新启动"
            @click="restart"
          >
            <Icon name="recent" />
          </button>
          <button class="round glass" :title="wide ? '退出全屏' : '全屏'" @click="expand">
            <Icon :name="wide ? 'shrink' : 'expand'" />
          </button>
        </div>
      </div>
      <article
        v-else-if="info && author"
        :key="g.id"
        class="scene"
        :style="{ '--direction': direction * 7 + '%' }"
      >
        <img
          v-if="!badCover && media(g.cover_url)"
          class="cover"
          :src="media(g.cover_url)"
          referrerpolicy="no-referrer"
          alt=""
          draggable="false"
          @error="badCover = true"
        />
        <div v-else class="artFallback"><Icon name="game" /></div>
        <div class="shade" />
        <div class="sceneTop row between">
          <div class="row">
            <button v-if="mode === 'hot'" class="glass plays" @click="open('ranking')">
              {{ ranking === 'heat' ? '小时热榜' : '点赞榜' }} · 第 {{ index + 1 }} 名 <Icon name="down" />
            </button>
            <div v-if="g.play_count != null" class="glass plays">
              <Icon name="play" />{{ num(g.play_count) }} 次游玩
            </div>
          </div>
          <button class="round glass" :title="wide ? '退出全屏' : '全屏'" @click="expand">
            <Icon :name="wide ? 'shrink' : 'expand'" />
          </button>
        </div>
        <div class="copy">
          <div class="titleLine">
            <h1>
              <button class="cut" :title="info.title" @click="open('detail')">{{ info.title }}</button>
            </h1>
            <div class="chips">
              <button v-for="tag in info.tags.slice(0, 3)" :key="tag" @click="open('tag', 0, tag)">
                {{ tag }}
              </button>
            </div>
          </div>
          <div class="byline">
            <button @click="open('profile', author.id)">@{{ author.username }}</button>
            <template v-if="info.description"
              ><i /><span
                class="cut"
                role="button"
                tabindex="0"
                @click="open('detail')"
                @keydown.enter="open('detail')"
                >{{ info.description }}</span
              ></template
            >
          </div>
          <div class="row between">
            <div class="row">
              <button class="primary cta" :disabled="launching" @click="start">
                <Icon name="playpad" />{{ launching ? '启动中…' : '开始游戏' }}
              </button>
              <button
                v-if="author.id === uid"
                class="btn glass manage"
                @click="open('versions', g.id, g.title)"
              >
                版本管理
              </button>
            </div>
            <div v-if="canStep" class="thumbnails row">
              <button
                v-for="(t, i) in thumbs"
                :key="t.id"
                class="thumb"
                :class="{ picked: t.id === g.id }"
                :title="t.title"
                :aria-label="t.title"
                :aria-pressed="t.id === g.id"
                @click="pick(first + i)"
              >
                <img :src="media(t.cover_url)" alt="" referrerpolicy="no-referrer" />
              </button>
            </div>
          </div>
        </div>
      </article>
    </section>
    <div id="rail" :inert="!!panel" v-if="g && author">
      <div class="reactions">
        <div class="author">
          <button :aria-label="author.username" :title="author.username" @click="open('profile', author.id)">
            <Avatar :person="author" />
          </button>
          <button
            v-if="author.id !== uid && !followed(author.id)"
            class="followIcon"
            title="关注作者"
            @click="toggleFollow(author)"
          >
            <Icon name="plus" />
          </button>
        </div>
        <button
          class="react"
          :class="{ liked: isLiked }"
          :disabled="likeBusy"
          :aria-label="isLiked ? '取消喜欢' : '喜欢'"
          :aria-pressed="!!isLiked"
          @click="toggleLike"
        >
          <span><Icon name="heart" /></span>{{ num(g.likes_count) }}
        </button>
        <button class="react" aria-label="评论" @click="open('comments', g.id)">
          <span><Icon name="chat" /></span>{{ replies ? num(replies.length) : '评论' }}
        </button>
        <button class="react" @click="open('share')">
          <span><Icon name="share" /></span>分享
        </button>
      </div>
      <div v-if="canStep && !entry" class="stepper">
        <button class="round" title="上一款 ↑" @click="step(-1)"><Icon name="up" /></button>
        <button class="round" title="下一款 ↓" @click="step(1)"><Icon name="down" /></button>
      </div>
    </div>
    <Panels v-if="panel" :key="panel.name + panel.id + panel.text" :view="panel" />
    <div id="toast" role="status" v-if="toast">{{ toast }}</div>
  </main>
</template>
