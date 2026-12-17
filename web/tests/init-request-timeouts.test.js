import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import test from 'node:test'

async function loadInitAPI(request) {
  const source = await readFile(new URL('../src/api/init.js', import.meta.url), 'utf8')
  const moduleSource = source.replace("import request from '@/utils/request'", 'const request = globalThis.__initTestRequest')
  globalThis.__initTestRequest = request
  try {
    return await import('data:text/javascript;base64,' + Buffer.from(moduleSource).toString('base64'))
  } finally {
    delete globalThis.__initTestRequest
  }
}

test('slow setup writes have dedicated deadlines without auto-retrying', async () => {
  const api = await loadInitAPI(config => config)
  const body = Object.freeze({ database: { type: 'postgres' } })
  const probe = api.testInitDatabase(body)
  assert.deepEqual(probe, { url: '/v1/public/test-db-connection', method: 'post', data: body, timeout: 35_000 })
  const init = api.initSystem(body)
  assert.deepEqual(init, { url: '/v1/public/init', method: 'post', data: body, timeout: 120_000 })
  assert.equal(api.getInitProgress().timeout, undefined)
  const view = await readFile(new URL('../src/view/init/useInit.js', import.meta.url), 'utf8')
  assert.match(view, /await testInitDatabase\(testData\)/)
  assert.match(view, /await initSystem\(requestData\)/)
})
