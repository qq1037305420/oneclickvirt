<template>
  <div class="traffic-page">
    <header>
      <h1>{{ t('admin.traffic.title') }}</h1>
      <p>{{ t('admin.traffic.instanceTrafficSubtitle') }}</p>
    </header>
    <el-card v-loading="overviewLoading">
      <template #header>
        <div class="traffic-toolbar">
          <strong>{{ t('admin.traffic.systemOverview') }}</strong>
          <el-button v-if="userStore.userType === 'admin'" :loading="syncing" @click="sync">
            {{ t('admin.traffic.syncAllTraffic') }}
          </el-button>
        </div>
      </template>
      <el-descriptions v-if="overview" :column="3">
        <el-descriptions-item :label="t('admin.traffic.monthlyTotalTraffic')">
          {{ overview.traffic?.formatted?.total_bytes ?? '—' }}
        </el-descriptions-item>
        <el-descriptions-item :label="t('admin.traffic.providerStats')">
          {{ overview.providers?.total ?? '—' }} · {{ t('admin.traffic.limited') }}: {{ overview.providers?.limited ?? '—' }}
        </el-descriptions-item>
        <el-descriptions-item :label="t('admin.traffic.totalInstances')">
          {{ overview.instances ?? '—' }}
        </el-descriptions-item>
      </el-descriptions>
      <el-alert v-else-if="overviewError" :title="t('admin.traffic.loadOverviewFailed')" type="error" :closable="false" />
    </el-card>

    <el-card>
      <template #header>
        <div class="traffic-toolbar">
          <strong>{{ t('admin.traffic.byInstance') }}</strong>
          <el-form inline @submit.prevent="search">
            <el-input v-model="draftName" maxlength="128" clearable :placeholder="t('admin.traffic.searchInstance')" />
            <el-button native-type="submit">{{ t('admin.traffic.searchInstance') }}</el-button>
            <el-button @click="refresh">{{ t('common.refresh') }}</el-button>
          </el-form>
        </div>
      </template>
      <el-alert v-if="listError" :title="listError" type="error" :closable="false" />
      <el-table v-loading="loading" :data="rows" row-key="id" :empty-text="t('admin.traffic.noTrafficData')">
        <el-table-column :label="t('admin.traffic.instance')" min-width="160">
          <template #default="{ row }">{{ row.name }} #{{ row.id }}</template>
        </el-table-column>
        <el-table-column prop="providerName" :label="t('admin.traffic.node')" min-width="130" />
        <el-table-column :label="t('admin.traffic.currentCycleUsage')" min-width="140">
          <template #default="{ row }">{{ row.usedMB == null ? '—' : formatMiB(row.usedMB) }}</template>
        </el-table-column>
        <el-table-column :label="t('admin.traffic.instanceQuota')" min-width="135">
          <template #default="{ row }">{{ row.limitMB > 0 ? formatMiB(row.limitMB) : t('admin.traffic.noInstanceQuota') }}</template>
        </el-table-column>
        <el-table-column :label="t('admin.traffic.trafficResetTime')" min-width="170">
          <template #default="{ row }">{{ row.resetsAt ? new Date(row.resetsAt).toLocaleString(locale) : '—' }}</template>
        </el-table-column>
        <el-table-column :label="t('admin.traffic.limitReason')" min-width="158">
          <template #default="{ row }">
            <el-tag v-if="row.nodeLimited || row.instanceLimitReason === 'provider'" type="danger">{{ t('admin.traffic.nodeLimited') }}</el-tag>
            <el-tag v-else-if="row.instanceLimited && row.instanceLimitReason === 'instance'" type="danger">{{ t('admin.traffic.instanceLimited') }}</el-tag>
            <el-tag v-else-if="row.instanceLimited" type="warning">{{ t('admin.traffic.limitedStatus') }}</el-tag>
            <el-tag v-else-if="!row.meteringEnabled" type="info">{{ t('admin.traffic.meteringOff') }}</el-tag>
            <span v-else>—</span>
          </template>
        </el-table-column>
        <el-table-column :label="t('common.actions')" min-width="115">
          <template #default="{ row }">
            <el-button link type="primary" :disabled="!row.meteringEnabled && row.limitMB === 0" @click="edit(row)">
              {{ t('admin.traffic.editQuota') }}
            </el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-pagination v-model:current-page="page" v-model:page-size="pageSize" :page-sizes="[10, 20, 50]" :total="total"
        layout="total, sizes, prev, pager, next" @current-change="load" @size-change="changeSize" />
    </el-card>

    <el-dialog v-model="editing" :title="t('admin.traffic.editQuota')" width="440px" :close-on-click-modal="!saving"
      :close-on-press-escape="!saving" :show-close="!saving">
      <p>{{ target?.name }} #{{ target?.id }}</p>
      <p>{{ t('admin.traffic.quotaHint') }}</p>
      <el-input-number v-model="limitMB" :min="0" :max="target?.meteringEnabled ? 2 ** 40 : 0" :precision="0" />
      <template #footer>
        <el-button :disabled="saving" @click="editing = false">{{ t('common.cancel') }}</el-button>
        <el-button type="primary" :loading="saving" :disabled="!Number.isSafeInteger(limitMB)" @click="save">
          {{ t('common.confirm') }}
        </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup>
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ElMessage } from 'element-plus'
import { getSystemTrafficOverview, getAdminInstanceTraffic, updateAdminInstanceTrafficQuota, syncAllTraffic } from '@/api/admin/traffic'
import { useUserStore } from '@/pinia/modules/user'

const { t, locale } = useI18n()
const userStore = useUserStore()
const overview = ref(null), overviewLoading = ref(false), overviewError = ref(false)
const draftName = ref(''), name = ref(''), page = ref(1), pageSize = ref(20)
const rows = ref([]), total = ref(0), loading = ref(false), listError = ref('')
const editing = ref(false), target = ref(null), limitMB = ref(0), saving = ref(false), syncing = ref(false)
let loadID = 0

function formatMiB(value) {
  const number = new Intl.NumberFormat(locale.value, { maximumFractionDigits: 2 })
  return value >= 1024 ? `${number.format(value / 1024)} GiB` : `${number.format(value)} MiB`
}
function search() { name.value = draftName.value.trim(); page.value = 1; return load() }
function changeSize() { page.value = 1; return load() }
async function load() {
  const id = ++loadID
  loading.value = true
  listError.value = ''
  try {
    const { data } = await getAdminInstanceTraffic({ name: name.value, page: page.value, pageSize: pageSize.value })
    if (id !== loadID) return
    rows.value = data.list
    total.value = data.total
  } catch (error) {
    if (id === loadID) {
      rows.value = []
      listError.value = error.userMessage || t('admin.traffic.operationError')
    }
  } finally {
    if (id === loadID) loading.value = false
  }
}
async function loadOverview() {
  if (overviewLoading.value) return
  overviewLoading.value = true
  try {
    overview.value = (await getSystemTrafficOverview()).data
    overviewError.value = false
  } catch {
    overviewError.value = true
  } finally {
    overviewLoading.value = false
  }
}
function refresh() { return Promise.all([load(), loadOverview()]) }
function edit(row) {
  target.value = row
  limitMB.value = row.meteringEnabled ? row.limitMB : 0
  editing.value = true
}
async function save() {
  if (saving.value || !target.value || !Number.isSafeInteger(limitMB.value)) return
  saving.value = true
  try {
    await updateAdminInstanceTrafficQuota(target.value.id, limitMB.value)
    editing.value = false
    ElMessage.success(t('admin.traffic.quotaSaved'))
    await load()
  } catch (error) {
    ElMessage.error(error.userMessage || t('admin.traffic.operationError'))
  } finally {
    saving.value = false
  }
}
async function sync() {
  if (syncing.value) return
  syncing.value = true
  try {
    await syncAllTraffic()
    ElMessage.success(t('admin.traffic.syncQueued'))
  } catch (error) {
    ElMessage.error(error.userMessage || t('admin.traffic.syncError'))
  } finally {
    syncing.value = false
  }
}
onMounted(refresh)
</script>

<style scoped>
.traffic-page { display: grid; gap: 16px; }
.traffic-toolbar { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 12px; }
.traffic-toolbar :deep(.el-form) { display: flex; flex-wrap: wrap; gap: 8px; }
.traffic-toolbar :deep(.el-input) { width: 220px; }
.el-pagination { margin-top: 14px; }
</style>
