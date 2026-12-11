const { test, expect } = require('@playwright/test');
const initialPassword = ['e2e', 'admin', 'password', '12345'].join('-');
const rotatedPassword = ['e2e', 'admin', 'password', '54321'].join('-');

test('password change invalidates old sessions and permits new login', async ({ page }) => {
  const pageErrors = [];
  page.on('pageerror', error => pageErrors.push(error.message));
  page.on('requestfailed', request => pageErrors.push('request failed: ' + request.url() + ' ' + (request.failure()?.errorText || '')));
  page.on('response', response => {
    if (response.status() >= 500 && !response.url().includes('/api/v1/monitor/traffic')) {
      pageErrors.push('unexpected HTTP ' + response.status() + ': ' + response.url());
    }
  });

  await page.goto('/');
  await expect(page.locator('.login-card')).toBeVisible();
  await page.getByPlaceholder('账号 (默认 admin)').fill('admin');
  await page.locator('.login-card input[type="password"]').fill(initialPassword);
  await page.locator('.login-card .el-button').click();
  await expect(page.locator('.top-bar')).toContainText('admin');

  const oldToken = await page.evaluate(() => localStorage.getItem('s5m_mihomo_token'));
  expect(oldToken).toBeTruthy();

  await page.locator('.el-menu-item').filter({ hasText: '系统维护' }).click();
  await page.locator('.el-form-item').filter({ hasText: '当前密码' }).locator('input').fill(initialPassword);
  await page.locator('.el-form-item').nth(1).locator('input').fill(rotatedPassword);
  await page.locator('.el-form-item').nth(2).locator('input').fill(rotatedPassword);
  await page.getByRole('button', { name: '修改密码并退出所有旧会话' }).click();
  await expect(page.locator('.login-card')).toBeVisible();

  const oldTokenStatus = await page.evaluate(async token => {
    const response = await fetch('/api/v1/auth/me', {
      headers: { Authorization: 'Bearer ' + token }
    });
    return response.status;
  }, oldToken);
  expect(oldTokenStatus).toBe(401);

  await page.getByPlaceholder('账号 (默认 admin)').fill('admin');
  await page.locator('.login-card input[type="password"]').fill(rotatedPassword);
  await page.locator('.login-card .el-button').click();
  await expect(page.locator('.top-bar')).toContainText('admin');

  await page.locator('.el-menu-item').filter({ hasText: '系统维护' }).click();
  await page.locator('.el-form-item').filter({ hasText: '当前密码' }).locator('input').fill(rotatedPassword);
  await page.locator('.el-form-item').nth(1).locator('input').fill(initialPassword);
  await page.locator('.el-form-item').nth(2).locator('input').fill(initialPassword);
  await page.getByRole('button', { name: '修改密码并退出所有旧会话' }).click();
  await expect(page.locator('.login-card')).toBeVisible();
  await page.getByPlaceholder('账号 (默认 admin)').fill('admin');
  await page.locator('.login-card input[type="password"]').fill(initialPassword);
  await page.locator('.login-card .el-button').click();
  await expect(page.locator('.top-bar')).toContainText('admin');

  expect(pageErrors).toEqual([]);
});
