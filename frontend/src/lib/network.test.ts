import assert from 'node:assert/strict'
import { test } from 'node:test'
import { addressLink } from './network.ts'

test('reconnects at the new address and retains the network tab through login', () => {
  assert.equal(
    addressLink('192.168.1.30/24', 'http://192.168.1.20:3000/'),
    'http://192.168.1.30:3000/?tab=network',
  )
  assert.equal(
    addressLink('192.168.1.20/24', 'http://192.168.1.20:3000/'),
    null,
  )
  assert.equal(
    addressLink('256.168.1.30/24', 'http://192.168.1.20:3000/'),
    null,
  )
})
