<script lang="ts" setup>
import { ref } from 'vue'
import { useDoorStore } from '../stores/door'
import BrandMark from '../components/BrandMark.vue'
import type { AppError } from '../lib/invoke'

const store = useDoorStore()

const englishName = ref('')
const password = ref('')
const serverURL = ref(store.state.server_url || '')
const submitting = ref(false)
const formError = ref('')

async function submit() {
  if (submitting.value) return
  formError.value = ''
  const name = englishName.value.trim().toLowerCase()
  if (!name) {
    formError.value = '请输入英文名'
    return
  }
  const server = serverURL.value.trim()
  if (!server) {
    formError.value = '请输入服务器地址'
    return
  }
  if (!/^[a-z][a-z0-9_-]{1,23}$/.test(name)) {
    formError.value = '英文名需以小写字母开头，可含字母、数字、下划线或短横线，长度 2-24 位'
    return
  }
  if (!password.value.trim()) {
    formError.value = '请输入共用口令'
    return
  }
  submitting.value = true
  try {
    await store.login(server, name, password.value)
    password.value = ''
  } catch (err) {
    const e = err as AppError
    formError.value = e.message || '登录失败，请稍后重试'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <section class="login">
    <div class="login__card">
      <BrandMark class="login__logo" :size="56" alt="帮开门" />
      <h1 class="login__title">帮开门</h1>
      <p class="login__subtitle">在门外喊一声，同事桌面客户端会响铃提醒</p>

      <p v-if="store.state.auth_notice" class="login__notice">{{ store.state.auth_notice }}</p>

      <form class="login__form" @submit.prevent="submit">
        <label class="login__field">
          <span class="login__label">英文名</span>
          <input
            v-model="englishName"
            class="login__input"
            type="text"
            autocomplete="username"
            placeholder="如 benny"
            spellcheck="false"
            :disabled="submitting"
          />
        </label>

        <label class="login__field">
          <span class="login__label">共用口令</span>
          <input
            v-model="password"
            class="login__input"
            type="password"
            autocomplete="current-password"
            placeholder="请输入团队共用口令"
            :disabled="submitting"
          />
        </label>

        <details class="login__server" :open="!store.state.server_url">
          <summary class="login__summary">服务器地址（{{ serverURL || '未预置，请填写' }}）</summary>
          <input
            v-model="serverURL"
            class="login__input"
            type="url"
            spellcheck="false"
            placeholder="https://your-server.example.com"
            :disabled="submitting"
          />
        </details>

        <p v-if="formError" class="login__error">{{ formError }}</p>

        <button class="login__submit" type="submit" :disabled="submitting">
          {{ submitting ? '登录中…' : '登录' }}
        </button>
      </form>

      <p class="login__hint">共用口令仅用于本次登录请求，不会保存在这台电脑上。</p>
    </div>
  </section>
</template>

<style scoped>
.login {
  display: flex;
  justify-content: center;
  padding: var(--space-8) var(--space-4);
}

.login__card {
  width: 100%;
  max-width: 420px;
  background: var(--bg-raised);
  border: 1px solid var(--border-subtle);
  border-radius: var(--radius-lg);
  box-shadow: var(--shadow-md);
  padding: var(--space-8);
}

.login__logo {
  margin-bottom: var(--space-4);
}

.login__title {
  margin: 0 0 var(--space-2);
  font-size: var(--font-size-xl);
}

.login__subtitle {
  margin: 0 0 var(--space-5);
  color: var(--text-2);
  font-size: var(--font-size-sm);
}

.login__notice {
  margin: 0 0 var(--space-4);
  padding: var(--space-3);
  border-radius: var(--radius-md);
  background: var(--color-primary-soft);
  color: var(--color-primary);
  font-size: var(--font-size-sm);
}

.login__form {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
}

.login__field {
  display: flex;
  flex-direction: column;
  gap: var(--space-2);
}

.login__label {
  color: var(--text-2);
  font-size: var(--font-size-sm);
}

.login__input {
  width: 100%;
  border: 1px solid var(--border-subtle);
  background: var(--bg-base);
  color: var(--text-1);
  padding: var(--space-2) var(--space-3);
  border-radius: var(--radius-md);
  font-size: var(--font-size-md);
}

.login__input:focus {
  outline: none;
  border-color: var(--color-primary);
}

.login__server {
  border: 1px dashed var(--border-subtle);
  border-radius: var(--radius-md);
  padding: var(--space-2) var(--space-3);
}

.login__summary {
  cursor: pointer;
  color: var(--text-3);
  font-size: var(--font-size-xs);
  user-select: none;
}

.login__server .login__input {
  margin-top: var(--space-2);
}

.login__error {
  margin: 0;
  color: var(--color-danger);
  font-size: var(--font-size-sm);
}

.login__submit {
  border: none;
  border-radius: var(--radius-md);
  padding: var(--space-3) var(--space-4);
  background: var(--color-primary);
  color: var(--color-on-danger);
  font-size: var(--font-size-md);
  font-weight: 600;
  cursor: pointer;
  transition: opacity var(--motion-fast) var(--ease-standard);
}

.login__submit:disabled {
  opacity: 0.6;
  cursor: default;
}

.login__hint {
  margin: var(--space-4) 0 0;
  color: var(--text-3);
  font-size: var(--font-size-xs);
}
</style>