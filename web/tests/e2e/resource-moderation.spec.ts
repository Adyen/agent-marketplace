import { expect, test } from '@playwright/test'

// spec: marketplace-resource-moderation/review-one-source-resource
// spec: marketplace-resource-moderation/accept-only-the-reviewed-risks
// spec: marketplace-resource-moderation/changed-evidence-warns-again
// spec: marketplace-resource-moderation/reject-until-lifted
// spec: marketplace-resource-moderation/lift-without-forcing-allow
const base = `http://127.0.0.1:${process.env.E2E_RESOURCE_MODERATION_PROXY_PORT}`
const moderationPath = '/api/v1/admin/registries/behavior-source-id/resources/skill/skill-one/moderation'

test('reviews one source resource against the live Marketplace API', async ({ page, request }) => {
  await page.goto(`${base}/admin/registries/behavior-source-id/resources`)
  await expect(page.getByRole('heading', { name: 'behavior-source', exact: true })).toBeVisible()
  const row = page.getByRole('article').filter({ hasText: 'skill-one' })
  await expect(row).toHaveCount(1)
  await expect(row).toContainText('Source Registry ID: behavior-source-id')
  await expect(row).toContainText('Security warning')
  await expect(row).toContainText('Assessment decision: warn')
  await expect(row).toContainText('initial reviewed finding')
  await expect(row).toContainText('dependency-audit')
  await expect(row).toContainText('Partial coverage')
  await expect(row).toContainText('A vulnerable dependency was reported')
  const cleanSibling = page.getByRole('article').filter({ hasText: 'command-one' })
  await expect(cleanSibling).toContainText('Assessment decision: allow')
  await expect(cleanSibling).not.toContainText('Security warning')

  const acceptResponse = page.waitForResponse(response => response.url().includes(moderationPath) && response.request().method() === 'POST')
  await row.getByRole('button', { name: 'Accept security risks', exact: true }).click()
  expect((await acceptResponse).status()).toBe(200)
  await expect(row).toContainText('Accepted for current content and findings')
  await expect(row).toContainText('Assessment decision: warn')
  await expect(row).toContainText('initial reviewed finding')

  const changed = await request.post(`${base}/__test/assessment`, { data: { message: 'changed reviewed finding' } })
  expect(changed.status()).toBe(200)
  const staleResponse = page.waitForResponse(response => response.url().includes(moderationPath) && response.request().method() === 'POST')
  await row.getByRole('button', { name: 'Reject resource', exact: true }).click()
  expect((await staleResponse).status()).toBe(409)
  await expect(row.getByRole('alert')).toContainText('stale_resource_review')
  await expect(row).toContainText('Accepted for current content and findings')
  await expect(row).not.toContainText('changed reviewed finding')

  await page.getByRole('button', { name: 'Reload resources', exact: true }).click()
  await expect(row).toContainText('Security warning')
  await expect(row).toContainText('changed reviewed finding')
  const rejectResponse = page.waitForResponse(response => response.url().includes(moderationPath) && response.request().method() === 'POST')
  await row.getByRole('button', { name: 'Reject resource', exact: true }).click()
  expect((await rejectResponse).status()).toBe(200)
  await expect(row).toContainText('Rejected')
  await expect(row.getByRole('button', { name: 'Accept security risks', exact: true })).toHaveCount(0)
  await expect(row.getByRole('button', { name: 'Lift rejection', exact: true })).toBeVisible()

  const collection = await request.get(`${base}/api/v1/resources/behavior-source/collection/behavior-bundle`)
  expect(collection.status()).toBe(200)
  const collectionResource = await collection.json() as { content_digest: string }
  const manifestResponse = await request.get(`${base}/api/v1/manifests/${encodeURIComponent(collectionResource.content_digest)}`)
  expect(manifestResponse.status()).toBe(200)
  const manifest = await manifestResponse.json() as { members: { kind: string, name: string }[] }
  expect(manifest.members).toEqual(expect.arrayContaining([
    expect.objectContaining({ kind: 'skill', name: 'skill-one' }),
    expect.objectContaining({ kind: 'command', name: 'command-one' }),
  ]))
  expect((await request.get(`${base}/api/v1/resources/behavior-source/skill/skill-one`)).status()).toBe(403)
  expect((await request.get(`${base}/api/v1/resources/behavior-source/command/command-one`)).status()).toBe(200)

  const liftResponse = page.waitForResponse(response => response.url().includes(moderationPath) && response.request().method() === 'POST')
  await row.getByRole('button', { name: 'Lift rejection', exact: true }).click()
  expect((await liftResponse).status()).toBe(200)
  await expect(row).toContainText('Security warning')
  await expect(row.getByRole('button', { name: 'Accept security risks', exact: true })).toBeVisible()
  expect((await request.get(`${base}/api/v1/resources/behavior-source/skill/skill-one`)).status()).toBe(200)
})
