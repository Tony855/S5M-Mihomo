const { test, expect } = require('@playwright/test');

test('admin can import, edit, delete proxies, and refresh system logs', async ({ page }) => {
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

  await page.getByRole('button', { name: '新增节点' }).click();
  let dialog = page.locator('.el-dialog').last();
  await dialog.locator('.el-form-item').filter({ hasText: '名称' }).locator('input').fill('e2e-lifecycle');
  await dialog.locator('.el-form-item').filter({ hasText: '服务器' }).locator('input').fill('127.0.0.1');
  await dialog.locator('.el-form-item').filter({ hasText: '端口' }).locator('input').fill('1082');
  await dialog.getByRole('button', { name: '保存' }).click();

  let row = page.locator('.el-table__row').filter({ hasText: 'e2e-lifecycle' });
  await expect(row).toBeVisible();

  await row.locator('.btn-action-edit').click();
  dialog = page.locator('.el-dialog').last();
  await dialog.locator('.el-form-item').filter({ hasText: '名称' }).locator('input').fill('e2e-lifecycle-edited');
  await dialog.getByRole('button', { name: '保存' }).click();
  row = page.locator('.el-table__row').filter({ hasText: 'e2e-lifecycle-edited' });
  await expect(row).toBeVisible();

  await page.getByRole('button', { name: '批量导入' }).click();
  dialog = page.locator('.el-dialog').last();
  await dialog.locator('textarea').fill('e2e-import socks5 127.0.0.1 1083');
  await dialog.getByRole('button', { name: '导入' }).click();
  await expect(dialog).toBeHidden();
  const importedRow = page.locator('.el-table__row').filter({ hasText: 'e2e-import' });
  await expect(importedRow).toBeVisible();

  page.once('dialog', dialogEvent => dialogEvent.accept());
  await expect(row.locator('.btn-action-del')).toBeVisible();
  await row.locator('.btn-action-del').click();
  await expect(page.locator('.el-table__row').filter({ hasText: 'e2e-lifecycle-edited' })).toHaveCount(0);

  page.once('dialog', dialogEvent => dialogEvent.accept());
  await importedRow.locator('.btn-action-del').click();
  await expect(page.locator('.el-table__row').filter({ hasText: 'e2e-import' })).toHaveCount(0);

  await page.locator('.el-menu-item').filter({ hasText: '系统维护' }).click();
  await expect(page.getByText('系统日志', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: '刷新日志' }).click();
  await expect(page.locator('.card-panel').filter({ hasText: '系统日志' })).toBeVisible();

  expect(pageErrors).toEqual([]);
});
