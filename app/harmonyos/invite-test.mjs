// Huawei Connect API, HarmonyOS invitation testing only.
import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { basename } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'

const [file, version, code] = process.argv.slice(2)
const groupId = process.env.HUAWEI_GROUP_ID
if (!groupId || !/^\d+\.\d+\.\d+$/.test(version) || !/^[1-9]\d*$/.test(code) ||
    basename(file) !== `Unic-${version}-${code}.app`) throw Error('Invalid release inputs')

const { client_id, client_secret } = JSON.parse(Buffer.from(process.env.HUAWEI_CLIENT_B64, 'base64'))
const headers = { 'Content-Type': 'application/json' }
async function request(path, body, query = {}, method = body ? 'POST' : 'GET') {
  const url = new URL('https://connect-api.cloud.huawei.com/api/' + path)
  if (headers.Authorization) url.search = new URLSearchParams({ ...query, appId: '6917625932905612012' })
  const response = await fetch(url, {
    headers, method, body: JSON.stringify(body), redirect: 'error', signal: AbortSignal.timeout(60000),
  })
  if (!response.ok) throw Error(`${path} HTTP ${response.status}`)
  const data = await response.json()
  if (headers.Authorization ? data.ret?.code !== 0 : !data.access_token) {
    throw Error(`${path} rejected, code ${data.ret?.code ?? 'unknown'}`)
  }
  return data
}

async function upload(path) {
  const bytes = readFileSync(path)
  const fileName = basename(path)
  const sha256 = createHash('sha256').update(bytes).digest('hex')
  const { urlInfo } = await request('publish/v2/upload-url/for-obs', undefined, {
    fileName, sha256, contentLength: bytes.length,
  })
  const result = await fetch(urlInfo.url, {
    method: 'PUT', headers: urlInfo.headers, body: bytes, redirect: 'error', signal: AbortSignal.timeout(300000),
  })
  if (result.status !== 200 || !urlInfo.objectId) throw Error(`Upload failed, HTTP ${result.status}`)
  return { fileName, objectId: urlInfo.objectId }
}

async function addPackage() {
  const { pkgVersion } = await request('publish/v2/test/version/pkg', {
    distributeMode: 1, file: await upload(file),
  })
  const [pkgId] = pkgVersion
  if (!pkgId) throw Error('Missing package ID')
  console.log('Huawei test package', pkgId)
  for (let i = 0; i < 60; i++) {
    await delay(10000)
    const { pkgStateList } = await request('publish/v3/package/compile/status', undefined, { pkgIds: pkgId })
    const state = pkgStateList.find(p => p.pkgId === pkgId)?.successStatus
    if (state === 0) return pkgId
    if (state !== 1) throw Error('Package unavailable. Check Huawei package management.')
  }
  throw Error('Package processing timed out. Check Huawei before retrying.')
}

const { access_token } = await request('oauth2/v1/token', {
  grant_type: 'client_credentials', client_id, client_secret,
})
Object.assign(headers, { client_id, Authorization: 'Bearer ' + access_token })
const pkgId = await addPackage()
const testDesc = `Unic ${version} (${code})`
const endpoint = 'publish/v2/test/app/version'
const { versionId } = await request(endpoint, { releaseType: 6, testType: 3, testDesc, onshelfSelfDetect: 0 })
if (!versionId) throw Error('Missing test version ID')
console.log('Huawei invitation test', versionId)
const startTime = Date.now() + 600000
await request(endpoint, {
  versionId, pkgId,
  deviceTypes: [{ deviceType: 4 }, { deviceType: 5 }],
  openTestInfo: {
    startTime, endTime: startTime + 14 * 86400000, testDesc,
    testTaskInfo: {
      groupInfos: [{ groupId, groupName: 'Unic CI', bind: 1 }],
      displayArea: '1', needShareLink: 1, needNotify: 0,
    },
  },
}, {}, 'PUT')
await request(endpoint + '/submit', { versionId })
console.log('Submitted for invitation test review', versionId)
