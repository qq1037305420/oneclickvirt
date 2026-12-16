import test from 'node:test'
import assert from 'node:assert/strict'
import { adminConsoleInstanceId } from '../src/utils/adminConsoleLink.js'

test('admin console link carries only a single numeric instance ID', () => {
  assert.equal(adminConsoleInstanceId('42'), '42')
  assert.equal(adminConsoleInstanceId('4294967295'), '4294967295')
  for (const value of ['0', '042', '-1', '4294967296', 'https://other.test', '42&token=x', ' 42', ['42', '43'], null]) {
    assert.equal(adminConsoleInstanceId(value), '')
  }
})
