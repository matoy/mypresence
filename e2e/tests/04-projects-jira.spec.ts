import { test, expect, ADMIN_USER, ADMIN_PASSWORD, loginLocal, logout, getMockState } from '../fixtures/test';

test.describe('04 - Manual Teams Mode, Jira Ticket Selection & Reports', () => {
  test('collaborator logs manual Jira ticket activity on /projects and admin views reports & logs', async ({
    page,
    request,
  }) => {
    await loginLocal(page, ADMIN_USER, ADMIN_PASSWORD);

    const usersResp = await page.request.get('/api/users');
    const users = (await usersResp.json()) as Array<{ id: number; email: string }>;
    const alice = users.find((u) => u.email === 'e2e.alice@example.com');
    expect(alice).toBeTruthy();

    // Admin creates Team in "Timesheets managed manually" mode linked to Jira project PRJ
    const teamRes = await page.request.post('/admin/teams', {
      data: {
        name: 'E2E Engineering Team',
        jira_space_key: 'PRJ',
        timesheets_managed_manually: true,
        require_activity_comment: false,
      },
    });
    expect(teamRes.ok()).toBeTruthy();
    const team = (await teamRes.json()) as { id: number };

    const addMemRes = await page.request.post(`/admin/teams/${team.id}/members`, {
      data: { user_id: alice!.id },
    });
    expect(addMemRes.ok()).toBeTruthy();

    await logout(page);
    await loginLocal(page, 'e2e.alice@example.com', 'AliceE2ENew#2026!');

    // Open /projects for 2026-12 (where Alice has 2026-12-01 billable presence)
    await page.goto('/projects?year=2026&month=12');
    const dayCard = page.locator('div[x-data*="projectsManualApp"] .space-y-4 > div', { hasText: '2026-12-01' });
    await expect(dayCard).toBeVisible();

    // Expand day card if collapsed and click + Add activity
    const addBtn = dayCard.locator('button', { hasText: '+' }).first();
    if (!(await addBtn.isVisible())) {
      await dayCard.locator('span:has-text("2026-12-01")').click();
    }
    await expect(addBtn).toBeVisible();
    await addBtn.click();

    // Select PRJ-101 from Jira mock suggestions
    const jiraInput = dayCard.locator('input[x-model="act._jiraSearch"]');
    await jiraInput.focus();
    const jiraOption = dayCard.locator('text=PRJ-101').first();
    await expect(jiraOption).toBeVisible();
    await jiraOption.dispatchEvent('mousedown');

    // Preset 100% & click Save
    await dayCard.locator('button:has-text("100")').click();
    await Promise.all([
      page.waitForResponse((r) => r.url().includes('/api/project-activities/day') && r.status() === 200),
      dayCard.locator('button.bg-primary').last().click(),
    ]);
    await expect(dayCard).toContainText('100% / 100%');

    // Verify mock Jira received the search request
    await expect
      .poll(async () => (await getMockState(request)).jira_requests.length)
      .toBeGreaterThan(0);

    // Log back as Admin -> inspect /admin/activity, /admin/projects-report, /admin/teams/{id}/logs, /admin/users/{id}/logs
    await logout(page);
    await loginLocal(page, ADMIN_USER, ADMIN_PASSWORD);

    await page.goto('/admin/activity?year=2026&month=12');
    await expect(page.locator('h1')).toBeVisible();

    await page.goto('/admin/projects-report?year=2026&month=12');
    await expect(page.locator('h1')).toBeVisible();

    // Verify synthetic activities report view, EPIC consolidated summary, Jira drill-down, filters, sorting & no horizontal scrollbar
    await page.goto(`/admin/projects-report?view=activities&team=${team.id}&year=2026&month=12`);
    await expect(page.locator('#activities-kpi-cards')).toBeVisible();
    await expect(page.locator('#jira-epics-summary')).toBeVisible();
    await expect(page.locator('#jira-epics-summary')).toContainText('PRJ-100');
    await expect(page.locator('#jira-epics-summary')).toContainText('Programme Modernisation 2026');
    await expect(page.locator('#jira-tickets-summary')).toContainText('PRJ-101');
    await expect(page.locator('#jira-tickets-summary')).toContainText('PRJ-100');
    await expect(page.locator('#jira-tickets-summary')).toContainText('Data Platform');
    await expect(page.locator('#collaborators-summary')).toContainText('Alice');

    // Expand PRJ-100 row in #jira-epics-summary -> shows child ticket PRJ-101
    const epicRow = page.locator('#jira-epics-summary tbody tr', { hasText: 'PRJ-100' }).first();
    await epicRow.click();
    await expect(page.locator('#jira-epics-summary')).toContainText('PRJ-101');

    // EPIC filter dropdown contains "PRJ-100" and filters + persists in URL
    const epicSelect = page.locator('#filter-epic');
    await expect(epicSelect).toContainText('PRJ-100');
    await epicSelect.selectOption('PRJ-100');
    await expect(page).toHaveURL(/epic=PRJ-100/);
    await page.reload();
    await expect(epicSelect).toHaveValue('PRJ-100');
    await expect(page.locator('#jira-tickets-summary')).toContainText('PRJ-101');
    await epicSelect.selectOption('');
    await expect(page).not.toHaveURL(/epic=/);

    // Filtering by EPIC key in Reference search also shows child tickets
    await page.locator('#filter-reference').fill('PRJ-100');
    await expect(page.locator('#jira-tickets-summary')).toContainText('PRJ-101');
    await page.locator('#filter-reference').fill('');

    // Domain/CC filter dropdown contains "Data Platform" and filters + persists in URL
    const domainCCSelect = page.locator('#filter-domain-cc');
    await expect(domainCCSelect).toContainText('Data Platform');
    await domainCCSelect.selectOption('Data Platform');
    await expect(page).toHaveURL(/domain_cc=Data(\+|%20)Platform/);
    await page.reload();
    await expect(domainCCSelect).toHaveValue('Data Platform');
    await expect(page.locator('#jira-tickets-summary')).toContainText('PRJ-101');
    await domainCCSelect.selectOption('');
    await expect(page).not.toHaveURL(/domain_cc=/);

    // Column sorting toggles aria-sort on both breakdown tables
    const jiraKeyHeader = page.locator('#jira-tickets-summary thead th').filter({ hasText: /Ticket/i }).first();
    await expect(jiraKeyHeader).toHaveAttribute('aria-sort', 'none');
    await jiraKeyHeader.locator('button').click();
    await expect(jiraKeyHeader).toHaveAttribute('aria-sort', 'ascending');
    await jiraKeyHeader.locator('button').click();
    await expect(jiraKeyHeader).toHaveAttribute('aria-sort', 'descending');

    const collabUserHeader = page.locator('#collaborators-summary thead th').first();
    await collabUserHeader.locator('button').click();
    await expect(collabUserHeader).toHaveAttribute('aria-sort', 'ascending');

    // Daily detail table is collapsed by default
    await expect(page.locator('#team-activities-table')).toBeHidden();

    // Clicking PRJ-101 row opens its drill-down showing contributor & date
    const ticketRow = page.locator('#jira-tickets-summary tr', { hasText: 'PRJ-101' }).first();
    await ticketRow.click();
    await expect(page.locator('#jira-tickets-summary')).toContainText('2026-12-01');

    // Expanding daily detail reveals #team-activities-table with PRJ-101 and NO horizontal overflow
    await page.locator('#daily-detail-section > button').click();
    await expect(page.locator('#team-activities-table')).toBeVisible();
    await expect(page.locator('#team-activities-table')).toContainText('PRJ-101');
    const detailOverflow = await page.locator('#daily-detail-section > div').evaluate((el) => el.scrollWidth > el.clientWidth);
    expect(detailOverflow).toBe(false);

    // URL filter persistence across reload
    await page.locator('#filter-reference').fill('PRJ-101');
    await expect(page).toHaveURL(/ref=PRJ-101/);
    await page.reload();
    await expect(page.locator('#filter-reference')).toHaveValue('PRJ-101');
    await expect(page.locator('#jira-tickets-summary')).toContainText('PRJ-101');

    await page.goto(`/admin/teams/${team.id}/logs`);
    await expect(page.locator('h1')).toBeVisible();

    await page.goto(`/admin/users/${alice!.id}/logs`);
    await expect(page.locator('h1')).toBeVisible();
  });
});
