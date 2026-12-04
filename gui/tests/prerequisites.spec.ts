import { expect, test } from '@playwright/test'
import { startHarness } from './harness'
import { distIndexExists, launchBuiltUserApp } from './app'

// spec: gui-shell/implied-and-unmet-rows-display-inline-prerequisite-badges
// spec: gui-shell/inspector-displays-requires-and-required-by-sections
// spec: gui-shell/clicking-a-prerequisite-or-dependent-jumps-to-that-resource
// spec: gui-shell/prerequisite-jump-dismisses-the-narrow-inspector-overlay
test('built GUI navigates directory-source prerequisites and keeps malformed declarations in Diagnostics', async ({ page }) => {
  if (!distIndexExists()) {
    throw new Error('built GUI assets missing: run the GUI build before the prerequisite journey')
  }

  const harness = await startHarness('user', {
    AM_LOCALAPI_USER_FIXTURE: 'prerequisites',
    AM_LOCALAPI_RELEASE_VERSION: 'dev',
  })
  try {
    await page.setViewportSize({ width: 1280, height: 800 })
    await launchBuiltUserApp(page, harness.bootstrap)

    const consumer = page.getByRole('option').filter({ hasText: 'consumer' })
    const helper = page.getByRole('option').filter({ hasText: 'helper' })
    const missing = page.getByRole('option').filter({ hasText: 'missing' })
    const malformed = page.getByRole('option').filter({ hasText: 'malformed' })
    const detail = page.locator('aside[aria-label="Detail"]')
    await expect(consumer).toBeVisible({ timeout: 60_000 })
    await expect(consumer.locator('.workspace__prerequisite')).toContainText('Unmet req')
    await expect(helper.locator('.workspace__prerequisite')).toContainText('Req')
    await expect(missing).toBeVisible()
    await expect(malformed.locator('.workspace__prerequisite')).toHaveCount(0)

    await consumer.click()
    const requires = detail.getByRole('region', { name: 'Requires' })
    await expect(requires).toBeVisible()
    const helperLink = requires.getByRole('button', { name: 'helper', exact: true })
    await expect(helperLink).toBeVisible()
    const missingText = requires.getByText('missing', { exact: true })
    await expect(missingText).toBeVisible()
    expect(await missingText.evaluate((element) => element.tagName)).not.toBe('BUTTON')
    expect(await missingText.evaluate((element) => element.tabIndex)).toBeLessThan(0)
    await expect(requires.getByRole('button', { name: 'missing', exact: true })).toHaveCount(0)

    await page.getByRole('button', { name: 'Search', exact: true }).click()
    const search = page.getByRole('searchbox', { name: 'Search resources' })
    await search.fill('consumer')
    await page.keyboard.press('Enter')
    await expect(page.getByRole('option')).toHaveCount(1)
    await helperLink.focus()
    await page.keyboard.press('Enter')

    await expect(search).toHaveCount(0)
    await expect(helper).toHaveAttribute('aria-selected', 'true')
    await expect(helper).toBeFocused()
    await expect(helper).toBeInViewport()
    await expect(detail).toBeVisible()
    await expect(detail.getByRole('region', { name: 'Requires', exact: true })).toHaveCount(0)
    const requiredBy = detail.getByRole('region', { name: 'Required by' })
    await expect(requiredBy).toContainText('consumer')
    const consumerLink = requiredBy.getByRole('button', { name: 'consumer', exact: true })
    await consumerLink.focus()
    await page.keyboard.press('Enter')
    await expect(consumer).toHaveAttribute('aria-selected', 'true')
    await expect(consumer).toBeFocused()
    await expect(consumer).toBeInViewport()
    await expect(detail).toBeVisible()

    await page.getByRole('button', { name: 'Toggle inspector' }).click()
    await expect(detail).toBeHidden()
    await page.setViewportSize({ width: 900, height: 800 })
    await consumer.click()
    await expect(page.locator('.gui-scrim')).toBeVisible()
    await expect(helperLink).toBeVisible()
    await helperLink.focus()
    await page.keyboard.press('Enter')
    await expect(helper).toHaveAttribute('aria-selected', 'true')
    await expect(helper).toBeFocused()
    await expect(helper).toBeInViewport()
    await expect(page.locator('.gui-scrim')).toHaveCount(0)
    await expect(detail).toBeHidden()
    await expect(detail).toHaveAttribute('inert', '')
    await helper.click({ trial: true })

    await page.setViewportSize({ width: 1280, height: 800 })
    await helper.click()
    await expect(detail).toBeVisible()

    await page.getByRole('button', { name: 'Show diagnostics' }).click()
    const diagnostics = page.locator('.gui-diagnostics-view')
    await expect(diagnostics).toContainText('requires item 0: unknown or unsupported kind')
    await page.getByRole('button', { name: 'All resources' }).click()
    await malformed.click()
    await expect(detail.getByRole('region', { name: 'Requires' })).toHaveCount(0)
    await expect(detail.getByRole('region', { name: 'Required by' })).toHaveCount(0)
  } finally {
    await harness.stop()
  }
})
