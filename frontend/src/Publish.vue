<script setup lang="ts">
import { ref, onUnmounted } from 'vue'
import { api, checkImage, fileBody, reason } from './api'
import { upload, waitReady } from './upload'
import { locked, notify } from './state'
import { navigate } from './feed'
import { date, type Version, type Detail } from './model'

const props = defineProps<{ gameId: number; name: string }>()
const uploadKey = ref(0)
const zip = ref<File>(),
  cover = ref<File>(),
  title = ref(''),
  description = ref(''),
  preview = ref('')
const busy = ref(false),
  error = ref(''),
  status = ref(''),
  versions = ref<Version[]>([]),
  rollback = ref<Version>()
let packageId = 0,
  coverUrl = '',
  controller: AbortController | undefined
onUnmounted(() => {
  controller?.abort()
  URL.revokeObjectURL(preview.value)
})
async function list() {
  try {
    const data = await api<{ versions: Version[] }>('/game/listVersions', { game_id: props.gameId })
    versions.value = data.versions
  } catch (e) {
    error.value = reason(e)
  }
}
if (props.gameId) list()
function choose(e: Event, isZip = false) {
  const file = (e.target as HTMLInputElement).files?.[0]
  error.value = ''
  if (isZip) {
    zip.value = file
    packageId = 0
    return
  }
  URL.revokeObjectURL(preview.value)
  cover.value = file
  preview.value = ''
  coverUrl = ''
  if (file)
    try {
      checkImage(file)
      preview.value = URL.createObjectURL(file)
    } catch (e) {
      error.value = reason(e)
    }
}
function progress(value: string) {
  status.value = value
}
async function submit(revert = false) {
  if (busy.value) return
  const game_id = props.gameId
  controller = new AbortController()
  const signal = controller.signal
  error.value = ''
  busy.value = true
  try {
    if (revert && rollback.value) {
      locked.value = true
      await api('/game/rollbackVersion', { game_id, target_version_id: rollback.value.version_id })
      rollback.value = undefined
      await list()
      notify('版本已切换，重新启动游戏后生效')
      return
    }
    if (!zip.value) throw Error('请选择 ZIP 包')
    if (!game_id) {
      if (!title.value.trim() || !cover.value) throw Error('请填写名称并选择封面')
      checkImage(cover.value)
    }
    if (!packageId) packageId = (await upload(zip.value, progress, signal)).package_id
    await waitReady(packageId, progress, signal)
    if (!game_id && !coverUrl) {
      progress('正在上传封面…')
      coverUrl = (await api<{ cover_url: string }>('/game/uploadCover', fileBody(cover.value!), signal))
        .cover_url
    }
    signal.throwIfAborted()
    locked.value = true
    progress('正在发布…')
    if (game_id) {
      await api('/game/updateVersion', { game_id, package_id: packageId })
      notify('新版本已上线，重新启动游戏后生效')
      locked.value = false
      uploadKey.value++
      packageId = 0
      zip.value = undefined
      await list()
    } else {
      const game = await api<Detail>('/game/publish', {
        package_id: packageId,
        cover_url: coverUrl,
        title: title.value.trim(),
        description: description.value.trim(),
      })
      locked.value = false
      notify('发布成功')
      navigate('works', game.id)
    }
  } catch (e) {
    if (!signal.aborted) error.value = reason(e)
  } finally {
    locked.value = false
    busy.value = false
    status.value = ''
  }
}
</script>
<template>
  <div class="stack">
    <template v-if="gameId">
      <h3>{{ name }}</h3>
      <div class="row between" v-for="v in versions" :key="v.version_id">
        <div>
          <b>V{{ v.version }}</b> ·
          <small>{{ date(v.created_at) }} · {{ Math.ceil(v.file_size / 1024) }} KB</small>
        </div>
        <small v-if="v.is_current" class="link">当前版本</small>
        <button v-else class="btn secondary" :disabled="busy" @click="rollback = v">切换版本</button>
      </div>
      <div v-if="rollback" class="stack">
        <p>确认将线上版本切换至 V{{ rollback.version }}？</p>
        <div class="row">
          <button class="btn secondary" :disabled="busy" @click="rollback = undefined">取消</button
          ><button class="btn primary" :disabled="busy" @click="submit(true)">确认切换</button>
        </div>
      </div>
      <div v-else>
        <h3>更新游戏</h3>
        <small>更新后仅保留最近 5 个版本，旧版本可能被清理。</small>
      </div>
    </template>
    <form v-if="!rollback" class="stack" @submit.prevent="submit()">
      <label class="field"
        >游戏包 · ZIP，最大 200 MiB<input
          type="file"
          class="box"
          :key="uploadKey"
          required
          accept=".zip"
          :disabled="busy"
          @change="choose($event, true)"
        /><small>根目录需有 index.html。大文件中断后重新选择同一文件，可续传已上传的分片。</small></label
      >
      <template v-if="!gameId">
        <label class="field"
          >封面 · JPG / PNG / WebP，最大 10 MiB<input
            type="file"
            class="box"
            accept=".jpg,.jpeg,.png,.webp"
            required
            :disabled="busy"
            @change="choose"
        /></label>
        <img v-if="preview" class="preview" :src="preview" alt="封面预览" />
        <label class="field"
          >游戏名称<input
            class="box"
            v-model="title"
            maxlength="255"
            required
            :disabled="busy"
            placeholder="为游戏起个名字"
        /></label>
        <label class="field"
          >游戏简介<textarea
            class="box"
            v-model="description"
            rows="3"
            maxlength="255"
            :disabled="busy"
            placeholder="介绍玩法，使用 #竞速 等标签"
          ></textarea>
        </label>
      </template>
      <button class="btn primary" :disabled="busy">
        {{ status || (gameId ? '上传并更新' : '发布游戏') }}
      </button>
    </form>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
  </div>
</template>
