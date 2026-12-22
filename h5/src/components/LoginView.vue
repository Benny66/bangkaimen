<script setup lang="ts">
import { ref } from 'vue'
import logoUrl from '../assets/logo.svg'

const props = defineProps<{
  loading: boolean
  notice?: string
  error?: string
}>()

const emit = defineEmits<{
  (e: 'submit', payload: { englishName: string; password: string }): void
  (e: 'clear-error'): void
}>()

const englishName = ref('')
const password = ref('')
const localError = ref('')

function onInput(): void {
  localError.value = ''
  emit('clear-error')
}

function submit(): void {
  localError.value = ''
  const name = englishName.value.trim()
  if (!name) {
    localError.value = '请输入英文名'
    return
  }
  if (!password.value) {
    localError.value = '请输入共用口令'
    return
  }
  emit('submit', { englishName: name, password: password.value })
}
</script>

<template>
  <main class="login">
    <section class="login__hero">
      <img class="login__badge" :src="logoUrl" width="72" height="72" alt="帮开门" />
      <h1 class="login__title">帮开门</h1>
      <p class="login__tagline">同事在玻璃门外，喊一声就有人来开</p>
    </section>

    <section class="login__card">
      <div v-if="props.notice" class="alert alert--notice" role="status">{{ props.notice }}</div>
      <div v-if="localError || props.error" class="alert alert--error" role="alert">
        {{ localError || props.error }}
      </div>

      <form class="login__form" novalidate @submit.prevent="submit">
        <label class="field">
          <span class="field__label">英文名</span>
          <input
            v-model="englishName"
            class="field__input"
            type="text"
            name="english_name"
            placeholder="例如 benny"
            autocapitalize="none"
            autocorrect="off"
            spellcheck="false"
            autocomplete="username"
            maxlength="24"
            enterkeyhint="next"
            :disabled="props.loading"
            @input="onInput"
          />
        </label>

        <label class="field">
          <span class="field__label">共用口令</span>
          <input
            v-model="password"
            class="field__input"
            type="password"
            name="password"
            placeholder="找同事要一下共用口令"
            autocomplete="off"
            enterkeyhint="go"
            :disabled="props.loading"
            @input="onInput"
          />
        </label>

        <button class="login__submit" type="submit" :disabled="props.loading">
          <span v-if="props.loading" class="spinner" aria-hidden="true"></span>
          {{ props.loading ? '登录中…' : '进入帮开门' }}
        </button>
      </form>

      <p class="login__hint">
        首次使用新英文名会自动登记成员；口令只用于本次校验，不会保存在本机。
      </p>
    </section>
  </main>
</template>

<style scoped>
.login {
  width: 100%;
  max-width: 440px;
  margin: 0 auto;
  padding: calc(28px + env(safe-area-inset-top)) 18px calc(28px + env(safe-area-inset-bottom));
}

.login__hero {
  text-align: center;
  padding: 14px 0 24px;
}

.login__badge {
  display: block;
  width: 72px;
  height: 72px;
  margin: 0 auto 14px;
  border-radius: 22px;
  box-shadow: 0 12px 28px rgba(37, 99, 235, 0.32);
}

.login__title {
  margin: 0;
  font-size: 30px;
  line-height: 1.2;
  letter-spacing: 0.04em;
  color: var(--text-strong);
  font-weight: 800;
}

.login__tagline {
  margin: 8px 0 0;
  color: var(--text-muted);
  font-size: 14px;
}

.login__card {
  background: var(--surface);
  border: 1px solid var(--border);
  border-radius: 22px;
  padding: 20px 18px 18px;
  box-shadow: 0 14px 36px rgba(22, 40, 76, 0.1);
}

.login__form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.field__label {
  font-size: 13px;
  font-weight: 600;
  color: var(--text);
}

.field__input {
  box-sizing: border-box;
  width: 100%;
  min-height: 48px;
  padding: 0 14px;
  border: 1.5px solid var(--border);
  border-radius: 12px;
  background: var(--surface-soft);
  color: var(--text-strong);
  font-size: 16px;
  outline: none;
  transition: border-color 0.15s ease, box-shadow 0.15s ease, background 0.15s ease;
}

.field__input::placeholder {
  color: var(--text-faint);
}

.field__input:focus {
  border-color: var(--primary);
  background: #fff;
  box-shadow: 0 0 0 3px rgba(37, 99, 235, 0.14);
}

.field__input:disabled {
  opacity: 0.65;
}

.login__submit {
  margin-top: 4px;
  min-height: 50px;
  border: none;
  border-radius: 14px;
  background: linear-gradient(135deg, #2563eb, #3b82f6);
  color: #fff;
  font-size: 16px;
  font-weight: 700;
  letter-spacing: 0.02em;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  cursor: pointer;
  box-shadow: 0 10px 22px rgba(37, 99, 235, 0.28);
  transition: transform 0.1s ease, opacity 0.15s ease;
  -webkit-tap-highlight-color: transparent;
}

.login__submit:active:not(:disabled) {
  transform: scale(0.985);
}

.login__submit:disabled {
  opacity: 0.7;
  cursor: default;
}

.login__hint {
  margin: 14px 2px 0;
  font-size: 12px;
  line-height: 1.6;
  color: var(--text-faint);
}

.spinner {
  width: 16px;
  height: 16px;
  border: 2px solid rgba(255, 255, 255, 0.45);
  border-top-color: #fff;
  border-radius: 50%;
  animation: spin 0.7s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
</style>