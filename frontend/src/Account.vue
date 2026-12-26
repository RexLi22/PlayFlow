<script setup lang="ts">
import { ref, nextTick } from 'vue'
import { api, session, setSession, fileBody, checkImage, checkPassword, type Session, reason } from './api'
import { me, uid, open, user, close, notify } from './state'
import Avatar from './Avatar.vue'
const props = defineProps<{ page: string }>()
const registering = ref(false),
  name = ref(props.page === 'edit' ? me.value?.username || session.value?.username || '' : '')
const password = ref(''),
  old = ref(''),
  bio = ref(me.value?.bio || ''),
  image = ref<File>()
const error = ref(''),
  busy = ref(false)
async function submit() {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    if (props.page === 'login') {
      checkPassword(password.value)
      if (!name.value.trim()) throw Error('请输入用户名')
      const body = { username: name.value.trim(), password: password.value }
      if (registering.value) {
        await api('/account/register', body)
        registering.value = false
      }
      const result = await api<Session>('/account/login', body)
      setSession(result)
      close()
      notify('欢迎，' + result.username)
    } else if (props.page === 'password') {
      checkPassword(password.value)
      await api('/account/changePassword', {
        username: session.value?.username,
        old_password: old.value,
        new_password: password.value,
      })
      setSession(null)
      await nextTick()
      open('login')
      notify('密码已修改，请重新登录')
    } else if (session.value) {
      const username = name.value.trim()
      if (!username) throw Error('用户名不能为空')
      if (image.value) checkImage(image.value)
      if (username !== session.value.username) {
        const result = await api<{ token: string }>('/account/rename', { new_username: username })
        setSession({ ...session.value, token: result.token, username })
      }
      if (image.value) await api('/account/uploadAvatar', fileBody(image.value))
      if (bio.value !== (me.value?.bio || ''))
        await api('/account/updateProfile', { bio: bio.value.trim() || ' ' })
      await user(uid.value, true)
      open('profile', uid.value)
      notify('资料已保存')
    }
  } catch (e) {
    error.value = reason(e)
    if (props.page === 'edit' && uid.value) user(uid.value, true).catch(() => {})
  } finally {
    busy.value = false
  }
}
function switchTab(register: boolean) {
  registering.value = register
  error.value = ''
}
</script>
<template>
  <form class="stack" @submit.prevent="submit">
    <template v-if="page === 'login'">
      <div class="row">
        <button
          type="button"
          class="tab"
          :class="{ selected: !registering }"
          @click="switchTab(false)"
        >
          登录
        </button>
        <button
          type="button"
          class="tab"
          :class="{ selected: registering }"
          @click="switchTab(true)"
        >
          注册
        </button>
      </div>
    </template>
    <template v-if="page === 'edit'">
      <div class="row">
        <Avatar v-if="me" :person="me" />
        <label class="field"
          >更换头像<input
            type="file"
            accept=".jpg,.jpeg,.png,.webp"
            @change="image = ($event.target as HTMLInputElement).files?.[0]"
        /></label>
      </div>
    </template>
    <label v-if="page !== 'password'" class="field"
      >用户名<input
        class="box"
        name="username"
        v-model="name"
        placeholder="请输入用户名"
        maxlength="255"
        autocomplete="username"
        required
    /></label>
    <label v-if="page === 'edit'" class="field"
      >简介<textarea class="box" v-model="bio" placeholder="介绍一下自己" maxlength="255" rows="3"></textarea>
    </label>
    <template v-else>
      <label v-if="page === 'password'" class="field"
        >原密码<input type="password" class="box" autocomplete="current-password" v-model="old" required
      /></label>
      <label class="field"
        >{{ page === 'password' ? '新密码' : '密码'
        }}<input
          class="box"
          type="password"
          v-model="password"
          name="password"
          :autocomplete="registering || page === 'password' ? 'new-password' : 'current-password'"
          placeholder="请输入密码"
          required
      /></label>
    </template>
    <p role="alert" v-if="error" class="error">{{ error }}</p>
    <button class="btn primary" :disabled="busy">
      {{ busy ? '提交中…' : page === 'login' ? (registering ? '注册并登录' : '登录') : '保存修改' }}
    </button>
  </form>
</template>
