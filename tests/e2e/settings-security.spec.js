const { test, expect } = require('@playwright/test');

test('settings UI saves encrypted DNS and API protects internal secrets', async ({ page }) => {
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
  await page.locator('.login-card input[type="password"]').fill('e2e-admin-password-12345');
  await page.locator('.login-card .el-button').click();
  await expect(page.locator('.top-bar')).toContainText('admin');

  await page.locator('.el-menu-item').filter({ hasText: '配置管理' }).click();
  const dnsInput = page.locator('textarea[placeholder*="每行一个地址"]');
  await dnsInput.fill('https://dns.google/dns-query');
  await page.getByRole('button', { name: '保存 DNS 设置' }).click();
  await expect(page.locator('.el-message').filter({ hasText: '上游 DNS 已保存' }).last()).toBeVisible();

  const checks = await page.evaluate(async () => {
    const token = localStorage.getItem('s5m_mihomo_token');
    const headers = { Authorization: 'Bearer ' + token };
    const read = await fetch('/api/v1/settings', { headers });
    const settings = await read.json();
    const rejected = await fetch('/api/v1/settings', {
      method: 'PUT',
      headers: { ...headers, 'Content-Type': 'application/json' },
      body: JSON.stringify({
        custom_dns_upstreams: '8.8.8.8',
        jwt_secret: 'attacker-controlled-secret'
      })
    });
    const afterResponse = await fetch('/api/v1/settings', { headers });
    const after = await afterResponse.json();
    return {
      readStatus: read.status,
      settings,
      rejectedStatus: rejected.status,
      after
    };
  });

  expect(checks.readStatus).toBe(200);
  expect(checks.settings.custom_dns_upstreams).toBe('https://dns.google/dns-query');
  expect(checks.settings).not.toHaveProperty('jwt_secret');
  expect(checks.settings).not.toHaveProperty('sub_token');
  expect(Object.keys(checks.settings).some(key => key.startsWith('mihomo_secret_'))).toBe(false);
  expect(checks.rejectedStatus).toBe(400);
  expect(checks.after.custom_dns_upstreams).toBe('https://dns.google/dns-query');

  expect(pageErrors).toEqual([]);
});
