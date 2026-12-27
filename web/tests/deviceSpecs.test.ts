// Calistirma: node --test web/tests/deviceSpecs.test.ts
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { diskLabel, hasSpecs, memoryLabel, osLabel, shortCPU, specsSummary } from '../app/utils/deviceSpecs.ts'

const threads = (n: number) => `${n} iş parçacığı`

test('hasSpecs: yok, bos nesne ve bos dizi gosterilmez', () => {
  assert.equal(hasSpecs(undefined), false)
  assert.equal(hasSpecs(null), false)
  assert.equal(hasSpecs({}), false)
  assert.equal(hasSpecs({ gpus: [], virtual: '', cpu_threads: 0 }), false)
  assert.equal(hasSpecs({ memory_total_mb: 1 }), true)
})

test('ozet satiri', () => {
  assert.equal(
    specsSummary({ os_name: 'Ubuntu 24.04', os_version: '24.04', cpu_model: 'AMD Ryzen 5 5600 6-Core Processor', cpu_threads: 8, memory_total_mb: 15872 }, 'tr-TR', threads),
    'Ubuntu 24.04 · Ryzen 5 5600 · 8 iş parçacığı · 15,5 GB',
  )
  assert.equal(specsSummary({ cpu_threads: 4 }, 'en-US', threads), '4 iş parçacığı')
  assert.equal(specsSummary({ disk_total_gb: 100 }, 'en-US', threads), '')
})

test('islemci adi ve sistem etiketi', () => {
  assert.equal(shortCPU('Intel(R) Core(TM) i5-8250U CPU @ 1.60GHz'), 'Core i5-8250U')
  assert.equal(shortCPU('11th Gen Intel(R) Core(TM) i7-1165G7 @ 2.80GHz'), 'Core i7-1165G7')
  assert.equal(shortCPU('Apple M2'), 'Apple M2')
  assert.equal(shortCPU('CPU'), 'CPU')
  assert.equal(osLabel({ os_name: 'macOS', os_version: '14.5' }), 'macOS 14.5')
  assert.equal(osLabel({ os_name: 'Windows 11 Pro', os_version: '10.0.22631' }), 'Windows 11 Pro')
  assert.equal(osLabel({ os_version: '1' }), '')
})

test('bellek ve disk: bilinmeyen bos', () => {
  assert.equal(memoryLabel(0, 'tr-TR'), '')
  assert.equal(memoryLabel(undefined, 'tr-TR'), '')
  assert.equal(memoryLabel(8192, 'en-US'), '8 GB')
  assert.equal(diskLabel(476, 'en-US'), '476 GB')
  assert.equal(diskLabel(0, 'en-US'), '')
})
