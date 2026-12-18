import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'

function read(path) {
  return readFileSync(new URL(path, import.meta.url), 'utf8')
}

test('WebUI, Controller, OpenAPI and OpenWrt agree on the release version', () => {
  const { version } = JSON.parse(read('../package.json'))
  const lock = JSON.parse(read('../package-lock.json'))
  assert.equal(lock.version, version)
  assert.equal(lock.packages[''].version, version)

  // The build jobs read these literal assignments from the package Makefile.
  const makefile = read('../../openwrt/Makefile')
  const field = (key) => makefile.match(new RegExp(`^${key}:=(\\S+)$`, 'm'))?.[1]
  assert.equal(field('TUNFLOW_VERSION'), version)
  assert.equal(field('TUNFLOW_WEBUI_VERSION'), version)
  assert.equal(field('PKG_VERSION'), version)
  assert.match(field('PKG_RELEASE'), /^\d+$/)
  assert.equal(field('TUNFLOW_PACKAGE_REVISION'), `r${field('PKG_RELEASE')}`)
  assert.equal(read('../../api/openapi.yaml').match(/^  version: (\S+)$/m)?.[1], version)
})
