<template>
  <main class="provision-console">
    <p v-if="error" role="alert">{{ error }}</p>
    <el-button v-else-if="ready" type="primary" @click="visible = true">打开控制台</el-button>
    <p v-else>正在验证控制台链接…</p>
    <VNCDialog v-if="ready" v-model="visible" :instance-id="instanceId" scope="provision" />
  </main>
</template>

<script setup>
import { ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import VNCDialog from '@/components/VNCDialog.vue'
import { exchangeProvisionConsoleTicket } from '@/api/console'

const route = useRoute()
const instanceId = ref('')
const ready = ref(false)
const visible = ref(false)
const error = ref('')

watch(() => [route.params.instanceId, route.params.ticket], async ([id, ticket], _, onCleanup) => {
  let cancelled = false
  onCleanup(() => { cancelled = true })
  ready.value = false
  visible.value = false
  error.value = ''
  instanceId.value = id
  try {
    if (!/^[1-9][0-9]{0,9}$/.test(id)) throw new Error('invalid instance')
    if (ticket) {
      // The route is hash-based. Remove the short-lived bearer from the
      // visible URL immediately without triggering a second navigation.
      window.history.replaceState(window.history.state, '', `#/provision-console/${id}`)
      const result = await exchangeProvisionConsoleTicket(id, ticket)
      if (!result.ok) throw new Error('invalid ticket')
    }
    if (!cancelled) {
      ready.value = true
      visible.value = true
    }
  } catch {
    if (!cancelled) error.value = '控制台链接已失效或无法连接，请从魔方财务重新打开。'
  }
}, { immediate: true })
</script>

<style scoped>
.provision-console { min-height: 100vh; display: grid; place-content: center; padding: 1rem; }
</style>
