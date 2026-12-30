import { test } from "node:test"
import assert from "node:assert/strict"
import { readFile } from "node:fs/promises"

test("container gets school bindings and original main prefix", async () => {
  const source = (await readFile(new URL("./index.js", import.meta.url), "utf8"))
    .replace('import { DurableObject } from "cloudflare:workers";',
      'class DurableObject { constructor(ctx, env) { this.ctx = ctx; this.env = env } }')
  const { SDMSContainer } = await import("data:text/javascript," + encodeURIComponent(source))
  let options
  const container = {
    images: { base: "local" },
    start(value) { options = value },
    setInactivityTimeout() {},
    getTcpPort() { return { fetch: async () => new Response("ok") } }
  }
  const env = { R2_BUCKET:"main", R2_SCHOOL_school2:"a", R2_SCHOOL_sample:"b", PRIVATE_VALUE:"unused" }
  await new SDMSContainer({container}, env).startAndWaitForPort()
  assert.equal(options.env.R2_BUCKET, "main")
  assert.equal(options.env.R2_PREFIX, "sdms")
  assert.equal(options.env.R2_SCHOOL_school2, "a")
  assert.equal(options.env.R2_SCHOOL_sample, "b")
  assert.equal(options.env.PRIVATE_VALUE, undefined)
})
