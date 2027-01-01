// Calistirma: node --test --experimental-strip-types web/tests/bugReport.test.ts
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { bugDiagnostics, invalidBugFields, serverBugFields, shortPlatform } from '../app/lib/bugReport.ts'

test('platform kisaltmasi', () => {
  assert.equal(shortPlatform('Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36'), 'Chrome 140 · Linux')
  assert.equal(shortPlatform('Mozilla/5.0 (Windows NT 10.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36 Edg/139.0'), 'Edge 139 · Windows')
  assert.equal(shortPlatform('Mozilla/5.0 (iPhone; CPU iPhone OS 18_0) AppleWebKit/605.1 (KHTML, like Gecko) Version/18.0 Mobile Safari/604.1'), 'Safari 18 · iOS')
  assert.equal(shortPlatform(''), '')
  assert.ok(shortPlatform('x'.repeat(200)).length <= 80)
})

test('tani metni bos alanlari atlar', () => {
  assert.equal(bugDiagnostics({ page: '/tunnels', version: '', platform: 'Chrome · Linux' }), 'page: /tunnels\nplatform: Chrome · Linux')
})

test('alan sinirlari', () => {
  assert.deepEqual(invalidBugFields('  ab ', 'kisa'), ['title', 'description'])
  assert.deepEqual(invalidBugFields('abc', '1234567890'), [])
  assert.deepEqual(invalidBugFields('a'.repeat(161), 'a'.repeat(8001)), ['title', 'description'])
})

test('sunucu 422 alanlari', () => {
  assert.deepEqual(serverBugFields({ error: { code: 'validation', field: 'title' } }), ['title'])
  assert.deepEqual(serverBugFields({ error: { code: 'validation', message: 'description: 10..8000 karakter' } }), ['description'])
  assert.deepEqual(serverBugFields({ error: { code: 'validation', fields: { title: 'x' } } }), ['title'])
  assert.deepEqual(serverBugFields(undefined), [])
})
