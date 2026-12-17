import { describe, expect, it } from "vitest";
import { signedInClient, verdictFixture } from "./helpers";

const UUID = "8667ba71-b85a-4004-af54-457a9734eed7";

function queueItem(overrides: Record<string, unknown> = {}) {
  return { verdict: verdictFixture(), combat_checks: ["reach.distance", "killaura.hitbox"], player_verdicts_7d: 3, ...overrides };
}

describe("review queue page", () => {
  it("renders queue items with a review link and an Unsure form", async () => {
    const { client, api } = await signedInClient("staff");
    api.json("GET", "/api/v1/review/queue", { items: [queueItem()] });
    const res = await client.get("/review");
    expect(res.status).toBe(200);
    const html = await res.text();
    expect(api.calls[0]!.url.searchParams.get("limit")).toBe("10");
    expect(html).toContain("Cheating = Confirm, Clean = Overturn, Unsure = hide for 7 days.");
    expect(html).toContain(`href="/players/${UUID}"`);
    expect(html).toContain("Suspect");
    expect(html).toContain("reach.distance");
    expect(html).toContain("Combat heuristics (killaura.hitbox x7)");
    expect(html).toContain("131.5");
    expect(html).toContain(`href="/verdicts/${verdictFixture().id}?from=review"`);
    expect(html).toContain('action="/review/skip"');
    expect(html).toContain(`name="player" value="${UUID}"`);
  });

  it("shows the empty state", async () => {
    const { client, api } = await signedInClient("staff");
    api.json("GET", "/api/v1/review/queue", { items: [] });
    const html = await (await client.get("/review")).text();
    expect(html).toContain("Nothing to review. New combat flags appear here within a day.");
  });

  it("links Review in the nav for staff and above, not for viewers", async () => {
    for (const role of ["staff", "admin", "owner"] as const) {
      const { client, api } = await signedInClient(role);
      api.json("GET", "/api/v1/review/queue", { items: [] });
      expect(await (await client.get("/review")).text(), role).toContain('<a href="/review"');
    }
    const viewer = await signedInClient("viewer");
    viewer.api.json("GET", "/api/v1/servers", { servers: [] });
    expect(await (await viewer.client.get("/servers")).text()).not.toContain('href="/review"');
    expect((await viewer.client.get("/review")).status).toBe(403);
    expect(viewer.api.callsTo("GET", "/api/v1/review/queue")).toHaveLength(0);
  });
});

describe("review skip", () => {
  it("posts the player for 7 days and redirects with a flash", async () => {
    const { client, csrf, api } = await signedInClient("staff");
    api.on("POST", "/api/v1/review/skip", () => new Response(null, { status: 204 }));
    const res = await client.post("/review/skip", { _csrf: csrf, player: UUID.toUpperCase() });
    expect(res.status).toBe(303);
    expect(res.headers.get("Location")).toBe("/review?ok=review_skipped");
    expect(api.callsTo("POST", "/api/v1/review/skip")[0]!.body).toEqual({ player: UUID, days: 7 });
    api.json("GET", "/api/v1/review/queue", { items: [] });
    expect(await (await client.get("/review?ok=review_skipped")).text()).toContain("Player hidden from the review queue for 7 days.");
  });

  it("rejects a bad player id and a viewer without calling the API", async () => {
    const { client, csrf, api } = await signedInClient("staff");
    const bad = await client.post("/review/skip", { _csrf: csrf, player: "not-a-uuid" });
    expect(bad.headers.get("Location")).toBe("/review?err=invalid");
    const viewer = await signedInClient("viewer");
    expect((await viewer.client.post("/review/skip", { _csrf: viewer.csrf, player: UUID })).status).toBe(403);
    expect(api.calls).toHaveLength(0);
    expect(viewer.api.calls).toHaveLength(0);
  });
});

describe("verdict page from=review", () => {
  it("shows the back link and carries from through both forms only for from=review", async () => {
    const { client, api } = await signedInClient("staff");
    api.json("GET", "/api/v1/verdicts/v1", verdictFixture({ id: "v1" }));
    const html = await (await client.get("/verdicts/v1?from=review")).text();
    expect(html).toContain("Back to review queue");
    expect(html.match(/name="from" value="review"/g)).toHaveLength(2);
    const other = await (await client.get("/verdicts/v1?from=https://evil.example")).text();
    expect(other).not.toContain("Back to review queue");
    expect(other).not.toContain('name="from"');
  });

  it("redirects to the review queue after confirm and overturn", async () => {
    const { client, csrf, api } = await signedInClient("staff");
    api.json("POST", /\/api\/v1\/verdicts\/.+\/(confirm|overturn)$/, {});
    expect((await client.post("/verdicts/v1/confirm", { _csrf: csrf, from: "review" })).headers.get("Location")).toBe("/review?ok=confirmed");
    expect((await client.post("/verdicts/v1/overturn", { _csrf: csrf, from: "review" })).headers.get("Location")).toBe("/review?ok=overturned");
  });

  it("ignores any other from value", async () => {
    const { client, csrf, api } = await signedInClient("staff");
    api.json("POST", /\/api\/v1\/verdicts\/.+\/(confirm|overturn)$/, {});
    for (const from of ["https://evil.example", "//evil.example", "/bans", "Review", ""]) {
      expect((await client.post("/verdicts/v1/confirm", { _csrf: csrf, from })).headers.get("Location"), from).toBe("/verdicts/v1?ok=confirmed");
    }
  });
});
