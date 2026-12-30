import assert from "node:assert/strict";
import { registerHooks } from "node:module";
import { test } from "node:test";

// Only the DurableObject base class needs a stand-in to load the Worker in Node.
const hooks = registerHooks({
	resolve(specifier, context, nextResolve) {
		if (specifier === "cloudflare:workers") {
			return {
				url: "data:text/javascript,export class DurableObject {}",
				shortCircuit: true,
			};
		}
		return nextResolve(specifier, context);
	},
});
const { default: worker, SDMSContainer } = await import("./index.js");
hooks.deregister();

test("only the Cloudflare client address reaches the container's trusted IP header", async () => {
	const gateway = Object.create(SDMSContainer.prototype);
	gateway.startAndWaitForPort = async () => {};
	gateway.ctx = { container: { getTcpPort: () => ({ fetch: (request) => request }) } };
	for (const address of [null, "192.0.2.17", "2001:db8::17"]) {
		const headers = new Headers({ "X-SDMS-Client-IP": "192.0.2.1", "X-Forwarded-For": "192.0.2.1" });
		if (address) headers.set("CF-Connecting-IP", address);
		const req = new Request("https://sdms.test/api/auth/login", { method: "POST", headers, body: "test" });
		const forwarded = await gateway.fetch(req);
		assert.equal(forwarded.headers.get("X-SDMS-Client-IP"), address);
		assert.equal(await forwarded.text(), "test");
	}
});

for (const [method, path] of [
	["GET", "/api/health"],
	["POST", "/api/auth/login"],
	["POST", "/api/uploads"],
]) {
	test(`HTTP ${method} ${path} is rejected before the container is accessed`, async () => {
		const request = new Request(`http://sdms.test${path}`, {
			method,
			headers: { "X-Forwarded-Proto": "https" },
			body: method === "POST" ? "test data" : undefined,
		});
		const response = await worker.fetch(request, {
			SDMS_CONTAINER: { getByName: () => assert.fail("Unexpected container lookup") },
		});
		assert.equal(response.status, 403);
		assert.equal(response.headers.get("Cache-Control"), "no-store");
		assert.equal(response.headers.has("Location"), false);
		assert.deepEqual(await response.json(), { status: 403, message: "HTTPS required" });
		assert.equal(request.bodyUsed, false);
	});

	test(`HTTPS ${method} ${path} forwards the original request and response`, async () => {
		const request = new Request(`https://sdms.test${path}`, {
			method,
			headers: { "X-Forwarded-Proto": "http" },
			body: method === "POST" ? "test data" : undefined,
		});
		const upstream = new Response("ok");
		const container = {
			fetch(forwarded) {
				assert.equal(forwarded, request);
				assert.equal(forwarded.bodyUsed, false);
				return upstream;
			},
		};
		const binding = {
			getByName(name) {
				assert.equal(name, "primary");
				return container;
			},
		};
		const response = await worker.fetch(request, { SDMS_CONTAINER: binding });
		assert.equal(response, upstream);
	});
}
