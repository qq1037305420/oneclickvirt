<template>
  <el-dialog
    v-model="visible"
    :title="t('admin.instances.provision')"
    width="min(560px, 95vw)"
    :close-on-click-modal="!submitting"
    :close-on-press-escape="!submitting"
    @open="loadProviders"
  >
    <el-form v-loading="loading" label-position="top" @submit.prevent="submit">
      <el-form-item :label="t('admin.instances.provider')" required>
        <el-select v-model="form.providerId" filterable style="width: 100%">
          <el-option v-for="node in providers" :key="node.id" :value="node.id" :label="node.name" />
        </el-select>
      </el-form-item>
      <el-form-item :label="t('admin.instances.instanceType')" required>
        <el-select v-model="form.instance_type" style="width: 100%">
          <el-option
            v-if="provider?.container_enabled"
            value="container"
            :label="t('admin.instances.typeContainer')"
          />
          <el-option v-if="provider?.vm_enabled" value="vm" :label="t('admin.instances.typeVM')" />
        </el-select>
      </el-form-item>
      <el-form-item :label="t('admin.instances.instanceName')">
        <el-input v-model.trim="form.name" />
      </el-form-item>
      <el-form-item :label="t('admin.instances.provisionImage')" required>
        <el-input v-model.trim="form.image" :placeholder="t('admin.instances.provisionImageHint')" />
      </el-form-item>
      <div class="sizes">
        <el-form-item :label="t('admin.instances.cpu')" required>
          <el-input-number v-model="form.cpu" :min="1" :precision="0" :controls="false" />
        </el-form-item>
        <el-form-item :label="t('admin.instances.memory') + ' (MB)'" required>
          <el-input-number v-model="form.memory" :min="1" :precision="0" :controls="false" />
        </el-form-item>
        <el-form-item :label="t('admin.instances.disk') + ' (GB)'" required>
          <el-input-number v-model="form.disk" :min="1" :precision="0" :controls="false" />
        </el-form-item>
      </div>
    </el-form>
    <template #footer>
      <el-button :disabled="submitting" @click="visible = false">{{ t('common.cancel') }}</el-button>
      <el-button type="primary" :disabled="!valid" :loading="submitting" @click="submit">
        {{ t('admin.instances.provision') }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup>
import { computed, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { useI18n } from 'vue-i18n'
import { createInstance, getProviderList } from '@/api/admin'

const visible = defineModel({ type: Boolean, required: true })
const emit = defineEmits(['created'])
const { t } = useI18n()
const providers = ref([])
const loading = ref(false)
const submitting = ref(false)
const form = reactive({ providerId: null, instance_type: '', name: '', image: '', cpu: 1, memory: 512, disk: 8 })
const provider = computed(() => providers.value.find(node => node.id === form.providerId))

watch(provider, node => {
  form.instance_type = node?.container_enabled ? 'container' : node?.vm_enabled ? 'vm' : ''
})

const valid = computed(() =>
  !!provider.value &&
  (form.instance_type === 'container' ? provider.value.container_enabled
    : form.instance_type === 'vm' && provider.value.vm_enabled) &&
  !!form.image && [form.cpu, form.memory, form.disk].every(n => Number.isInteger(n) && n > 0))

async function loadProviders() {
  loading.value = true
  try {
    const nodes = []
    let page = 1
    for (;;) {
      const response = await getProviderList({ page, pageSize: 100 })
      if (response.code !== 200) throw new Error(response.msg)
      const { list = [], total = 0 } = response.data || {}
      nodes.push(...list)
      if (!list.length || nodes.length >= total) break
      page += 1
    }
    providers.value = nodes.filter(node => !node.isFrozen &&
      (node.container_enabled || node.vm_enabled) &&
      (node.connectionType === 'agent' ? node.agentStatus === 'online' : ['active', 'partial'].includes(node.status)))
    if (!providers.value.some(node => node.id === form.providerId)) {
      form.providerId = providers.value[0]?.id ?? null
    }
  } catch (error) {
    providers.value = []
    ElMessage.error(error.response?.data?.msg || t('admin.providers.loadProvidersFailed'))
  } finally {
    loading.value = false
  }
}

async function submit() {
  if (!valid.value || submitting.value) return
  submitting.value = true
  try {
    const response = await createInstance({ ...form })
    if (response.code !== 200) throw new Error(response.msg)
    ElMessage.success(t('admin.instances.provisionQueued', { id: response.data.taskId }))
    visible.value = false
    form.name = ''
    emit('created')
  } catch (error) {
    ElMessage.error(error.response?.data?.details || error.response?.data?.msg || error.message || t('common.operationFailed'))
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.sizes { display: flex; flex-wrap: wrap; gap: 12px }
</style>
