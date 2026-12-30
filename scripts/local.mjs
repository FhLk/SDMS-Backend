// Windows local preview using the disposable PostgreSQL volume and sibling web project.
import { execFileSync, spawn } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { existsSync, mkdirSync, statSync, writeFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { createRequire } from 'node:module'
import { resolve } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'

const root = resolve(import.meta.dirname, '..')
const frontend = resolve(root, '../SDMS-Frontend-prd')
const cache = resolve(root, '.cache')
const stopFile = resolve(cache, 'local.stop')
const host = '127.0.0.1'
const api = 'http://127.0.0.1:8081'
const dsn = 'postgres://sdms:sdms@127.0.0.1:55436/sdms_multischool_test?sslmode=disable&search_path=sdms'
const compose = (...args) => execFileSync('docker', [
  '--host', 'npipe:////./pipe/docker_engine', 'compose', '-p', 'sdms-multischool-local',
  '-f', 'compose.multischool.yaml', ...args,
], { cwd: root, stdio: 'inherit', env: { ...process.env, COMPOSE_DISABLE_ENV_FILE: '1' } })

mkdirSync(cache, { recursive: true })
if (process.argv[2] === 'stop') {
  writeFileSync(stopFile, 'stop')
  await delay(1000)
  compose('stop', 'testdb')
  process.exit(0)
}

const backendEnv = {
  ...process.env, SDMS_LOCAL_TEST: '1', DATABASE_URL: dsn, MIGRATION_DATABASE_URL: dsn,
  DB_SCHEMA: 'sdms', JWT_SECRET: randomUUID(), SESSION_COOKIE_SECURE: 'false',
  SERVER_HOST: host, SERVER_PORT: '8081', FILE_STORAGE_DRIVER: 'local',
  LOCAL_UPLOAD_DIR: resolve(cache, 'school-test-files'),
  GOCACHE: resolve(cache, 'go-build-test'), GOPROXY: 'off', GOTOOLCHAIN: 'local',
}
const options = { cwd: root, env: backendEnv, stdio: 'inherit', windowsHide: true }
const binary = resolve(cache, 'local-api.exe')
const next = createRequire(resolve(frontend, 'package.json'))('next')
compose('up', '-d', '--wait', '--pull', 'never', 'testdb')
execFileSync('go', ['build', '-buildvcs=false', '-o', binary, './cmd/api'], options)
execFileSync('go', ['run', '-buildvcs=false', './cmd/migrate'], options)
const backend = spawn(binary, [], options)
const shutdown = (code) => {
  if (backend.exitCode === null) backend.kill()
  process.exit(code)
}
backend.on('exit', code => process.exit(code ?? 1))
process.on('exit', () => { if (backend.exitCode === null) backend.kill() })
process.once('SIGINT', () => shutdown(0))
process.once('SIGTERM', () => shutdown(0))
const started = Date.now()
setInterval(() => {
  if (existsSync(stopFile) && statSync(stopFile).mtimeMs >= started) shutdown(0)
}, 400).unref()

// Use installed system fonts for the offline preview.
const fonts = resolve(cache, 'local-fonts.json')
writeFileSync(fonts, JSON.stringify({
  'https://fonts.googleapis.com/css2?family=IBM+Plex+Sans+Thai:wght@500;600;700&display=swap':
    "@font-face {font-family: 'IBM Plex Sans Thai'; src: local('IBM Plex Sans Thai'),local('Tahoma')}",
  'https://fonts.googleapis.com/css2?family=Sarabun:wght@400;500;600;700&display=swap':
    "@font-face {font-family: 'Sarabun'; src: local('Sarabun'),local('Tahoma')}",
}))
process.chdir(frontend)
Object.assign(process.env, {
  API_ORIGIN: api, NEXT_TELEMETRY_DISABLED: '1', NEXT_FONT_GOOGLE_MOCKED_RESPONSES: fonts,
  NODE_ENV: 'development',
})
const web = next({ dev: true, webpack: true, dir: frontend, hostname: host, port: 3000 })
await web.prepare()
const handle = web.getRequestHandler()
createServer((req, res) => handle(req, res)).listen(3000, host, () => {
  console.log('SDMS local http://127.0.0.1:3000/login')
})
