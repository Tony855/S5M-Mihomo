const { test, expect } = require('@playwright/test');

test('admin can import proxy nodes from a text file', async ({ page }) => {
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

  await page.locator('.el-menu-item').filter({ hasText: '代理管理' }).click();
  await page.getByRole('button', { name: '批量导入' }).click();
  const dialog = page.locator('.el-dialog').last();
  await dialog.getByRole('tab', { name: '上传文件' }).click();
  await dialog.locator('input[type="file"]').setInputFiles({
    name: 'proxies.txt',
    mimeType: 'text/plain',
    buffer: Buffer.from('e2e-file-import socks5 127.0.0.1 1084\n')
  });

  await expect(dialog.getByText('文件已解析，共 1 条数据')).toBeVisible();
  await dialog.getByRole('button', { name: '导入' }).click();
  await expect(dialog).toBeHidden();

  const row = page.locator('.el-table__row').filter({ hasText: 'e2e-file-import' });
  await expect(row).toBeVisible();
  page.once('dialog', event => event.accept());
  await row.locator('.btn-action-del').click();
  await expect(page.locator('.el-table__row').filter({ hasText: 'e2e-file-import' })).toHaveCount(0);
  expect(pageErrors).toEqual([]);
});
