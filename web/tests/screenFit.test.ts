// Calistirma: node --test web/tests/screenFit.test.ts
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { FIT_CAP, FIT_MIN, fitWidth } from '../app/lib/screenFit.ts'

test('yayin genisligi izleyicinin fiziksel piksel genisligine uyar', () => {
  // telefon: 390 CSS px, 3x ekran = 1170 fiziksel -> bir ust adim 1280
  assert.equal(fitWidth(390, 3), 1280)
  // yan menulu panel penceresi: 1112 CSS px, 1x -> 1120
  assert.equal(fitWidth(1112, 1), 1120)
  // tam adimda yukari yuvarlanmaz
  assert.equal(fitWidth(1280, 1), 1280)
  // cok kucuk pencere: taban
  assert.equal(fitWidth(200, 1), FIT_MIN)
  // buyuk ekran: tavan (daha fazlasi menuden secilir)
  assert.equal(fitWidth(2560, 2), FIT_CAP)
  assert.equal(fitWidth(2560, 2, 0, 3840), 3840)
})

test('kaynak daha darsa kaynaga kirpilir, sonuc cifttir', () => {
  assert.equal(fitWidth(1900, 1, 1366), 1366)
  assert.equal(fitWidth(1900, 1, 1365), 1364)
  // taban, kaynaktan buyuk olamaz
  assert.equal(fitWidth(100, 1, 500), 500)
})

test('gecersiz girdi otomatik secimi atlatir', () => {
  assert.equal(fitWidth(0, 2), 0)
  assert.equal(fitWidth(Number.NaN, 2), 0)
  assert.equal(fitWidth(-5, 1), 0)
  // gecersiz piksel orani 1 sayilir; asiri oran 4 ile sinirlanir
  assert.equal(fitWidth(800, Number.NaN), 800)
  assert.equal(fitWidth(800, 0), 800)
  assert.equal(fitWidth(300, 10), 1280)
})
