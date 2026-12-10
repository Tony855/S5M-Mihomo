const { test, expect } = require('@playwright/test');

test('admin can manage a proxy, publish config, and backup/restore from the browser', async ({ page }) => {
  const pageErrors = [];
  page.on('pageerror', error => pageErrors.push(error.message));
  page.on('console', message => {
    if (message.type() === 'error' && !message.text().startsWith('Failed to load resource: the server responded with a status of 502 (Bad Gateway)')) {
      pageErrors.push(message.text());
    }
  });
  page.on('requestfailed', request => pageErrors.push('request failed: ' + request.url() + ' ' + (request.failure()?.errorText || '')));
  page.on('response', response => {
    if (response.status() >= 500 && !response.url().includes('/api/v1/monitor/traffic')) {
      pageErrors.push('unexpected HTTP ' + response.status() + ': ' + response.url());
    }
  });

  await page.goto('/', { waitUntil: 'load' });
  await expect(page.locator('.login-card')).toBeVisible();
  await expect(page.getByPlaceholder('账号 (默认 admin)')).toBeVisible();
  await expect(page.locator('.login-card input[type="password"]')).toBeVisible();
  await page.getByPlaceholder('账号 (默认 admin)').fill('admin');
  await page.locator('.login-card input[type="password"]').fill('e2e-admin-password-12345');
  await page.locator('.login-card .el-button').click();
  await expect(page.locator('.top-bar')).toContainText('admin');

  await page.locator('.el-menu-item').filter({ hasText: '代理管理' }).click();
  await page.getByRole('button', { name: '新增节点' }).click();
  const dialog = page.locator('.el-dialog').last();
  await expect(dialog).toBeVisible();
  await dialog.locator('.el-form-item').filter({ hasText: '名称' }).locator('input').fill('e2e-proxy');
  await dialog.locator('.el-form-item').filter({ hasText: '服务器' }).locator('input').fill('127.0.0.1');
  await dialog.locator('.el-form-item').filter({ hasText: '端口' }).locator('input').fill('1080');
  await dialog.getByRole('button', { name: '保存' }).click();
  await expect(page.locator('.el-table')).toContainText('e2e-proxy');
  await page.setViewportSize({ width: 390, height: 844 });
  const mobileCard = page.locator('.proxy-mobile-card').filter({ hasText: 'e2e-proxy' });
  await expect(mobileCard).toBeVisible();
  await expect(mobileCard.locator('.proxy-mobile-actions')).toBeVisible();
  await page.setViewportSize({ width: 1280, height: 720 });

  await page.locator('.el-menu-item').filter({ hasText: '配置管理' }).click();
  await page.getByRole('button', { name: '生成预览' }).click();
  const preview = page.locator('textarea[placeholder*="点击生成预览"]');
  await expect(preview).toHaveValue(/mixed-port:/);
  await page.getByRole('button', { name: '验证并应用到本机 Mihomo' }).click();
  await expect(page.locator('.el-message').filter({ hasText: '发布成功' }).last()).toBeVisible();

  await page.locator('.el-menu-item').filter({ hasText: '系统维护' }).click();
  const [download] = await Promise.all([
    page.waitForEvent('download'),
    page.getByRole('button', { name: '下载数据库备份' }).click()
  ]);
  expect(download.suggestedFilename()).toBe('s5m_backup.db');

  const backupPath = await download.path();
  expect(backupPath).toBeTruthy();
  await page.locator('input[type="file"]').setInputFiles(backupPath);
  page.once('dialog', dialogEvent => dialogEvent.accept());
  await page.getByRole('button', { name: '验证并恢复备份' }).click();
  await expect(page.locator('.el-message').filter({ hasText: '数据库已通过完整性校验' }).last()).toBeVisible();

  expect(pageErrors).toEqual([]);
});
