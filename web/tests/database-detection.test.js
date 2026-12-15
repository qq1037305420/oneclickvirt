import test from 'node:test'
import assert from 'node:assert/strict'
import { applyDetectedDatabaseType, databaseRequestMatches, fillDatabaseDefaults, fillDatabasePort } from '../src/view/init/databaseDetection.js'

test('detected engine changes only the label in either direction', () => {
  for (const type of ['mysql', 'mariadb']) {
    const form = { type, host: '2001:db8::1', port: '3307', password: ' literal@:/? ' }
    const previous = { ...form }
    const actual = type === 'mysql' ? 'mariadb' : 'mysql'
    assert.equal(applyDetectedDatabaseType(form, { type: actual }), true)
    assert.deepEqual(form, { ...previous, type: actual })
    fillDatabasePort(form, actual)
    assert.equal(form.port, '3307')
  }
})

test('invalid detection is ignored and only an empty port gets a default', () => {
  const form = { type: 'mariadb', port: '' }
  assert.equal(applyDetectedDatabaseType(form, { type: 'unknown' }), false)
  assert.equal(form.type, 'mariadb')
  fillDatabasePort(form, 'mariadb')
  assert.equal(form.port, '3306')
})

test('selecting PostgreSQL switches default root username but preserves custom usernames', () => {
  const form = { type: 'mysql', port: '3306', username: 'root' }
  fillDatabaseDefaults(form, 'postgres')
  assert.equal(form.port, '5432')
  assert.equal(form.username, 'postgres')

  form.username = 'custom-role'
  fillDatabaseDefaults(form, 'mysql')
  assert.equal(form.port, '3306')
  assert.equal(form.username, 'custom-role')
})

test('normalizes PostgreSQL and applies its default port', () => {
  const form = { type: 'mysql', port: '3306' }
  assert.equal(applyDetectedDatabaseType(form, { type: ' PostgreSQL ' }), true)
  assert.equal(form.type, 'postgres')
  fillDatabasePort(form, form.type)
  assert.equal(form.port, '5432')
})

test('initial PostgreSQL recommendation corrects the initial MySQL port', () => {
  const form = { type: 'mysql', port: '3306' }
  form.type = 'postgres'
  fillDatabasePort(form, form.type)
  assert.equal(form.port, '5432')
})

test('switching database engines replaces only the other engine default port', () => {
  const form = { type: 'postgres', port: '5432' }
  fillDatabasePort(form, 'mysql')
  assert.equal(form.port, '3306')
  form.port = '5544'
  fillDatabasePort(form, 'postgres')
  assert.equal(form.port, '5544')
})

test('a delayed test result must not change a newer connection form', () => {
  const request = { type: 'mysql', host: 'old-db', port: '3307', username: 'user', password: 'old' }
  assert.equal(databaseRequestMatches({ ...request }, request), true)
  for (const key of Object.keys(request)) {
    assert.equal(databaseRequestMatches({ ...request, [key]: 'changed' }, request), false)
  }
})
