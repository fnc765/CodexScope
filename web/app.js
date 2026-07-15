'use strict';

const qs = (selector) => document.querySelector(selector);
const qsa = (selector) => Array.from(document.querySelectorAll(selector));

const state = {
  token: '',
  report: null,
  sessionSort: { key: 'updated', direction: 'desc' },
  chartGeometry: null,
};

const elements = {};

window.addEventListener('DOMContentLoaded', () => {
  bindElements();
  state.token = readToken();
  bindEvents();
  if (!state.token) {
    showError('ローカルアクセストークンがありません。CodexScope.exe を再起動してください。');
    setScanStatus('接続できません', 'アクセストークンなし');
    return;
  }
  loadReport();
});

function bindElements() {
  [
    'rescanButton', 'exportJsonButton', 'exportCsvButton', 'printButton', 'shutdownButton',
    'daysSelect', 'archivedToggle', 'redactToggle', 'errorBanner', 'emptyState', 'emptyMessage',
    'dashboard', 'scanStatus', 'scanMeta', 'totalTokens', 'totalTokensDetail', 'userTokens',
    'userSessions', 'reviewTokens', 'reviewSessions', 'reviewRatio', 'reviewCount', 'reviewOutcomes',
    'compactions', 'coverage', 'inputTokens', 'cachedTokens', 'outputTokens', 'reasoningTokens',
    'dailyChart', 'chartTooltip', 'sessionSearch', 'sessionRows', 'sessionTableNote', 'commandRows',
    'commandEmpty', 'codexHome', 'diagnosticGrid', 'sqliteList', 'methodologyList', 'versionLabel',
  ].forEach((id) => { elements[id] = document.getElementById(id); });
}

function readToken() {
  const params = new URLSearchParams(window.location.search);
  const token = params.get('token') || sessionStorage.getItem('codexscopeToken') || '';
  if (token) {
    sessionStorage.setItem('codexscopeToken', token);
    history.replaceState(null, '', window.location.pathname);
  }
  return token;
}

function bindEvents() {
  elements.daysSelect.addEventListener('change', loadReport);
  elements.archivedToggle.addEventListener('change', loadReport);
  elements.redactToggle.addEventListener('change', () => {
    document.body.classList.toggle('publication-mode', elements.redactToggle.checked);
    loadReport();
  });
  elements.rescanButton.addEventListener('click', rescan);
  elements.exportJsonButton.addEventListener('click', () => downloadReport('/api/export.json', 'codexscope-report.json'));
  elements.exportCsvButton.addEventListener('click', () => downloadReport('/api/export.csv', 'codexscope-sessions.csv'));
  elements.printButton.addEventListener('click', () => window.print());
  elements.shutdownButton.addEventListener('click', shutdownApp);
  elements.sessionSearch.addEventListener('input', renderSessions);
  qsa('#sessionTable th[data-sort]').forEach((th) => {
    th.addEventListener('click', () => updateSort(th.dataset.sort));
  });
  window.addEventListener('resize', debounce(() => renderChart(), 120));
  elements.dailyChart.addEventListener('mousemove', showChartTooltip);
  elements.dailyChart.addEventListener('mouseleave', () => { elements.chartTooltip.hidden = true; });
}

function currentQuery() {
  const params = new URLSearchParams();
  params.set('days', elements.daysSelect.value);
  params.set('archived', String(elements.archivedToggle.checked));
  params.set('redact', String(elements.redactToggle.checked));
  return params.toString();
}

async function api(path, options = {}) {
  const headers = new Headers(options.headers || {});
  headers.set('X-CodexScope-Token', state.token);
  if (options.body && !headers.has('Content-Type')) headers.set('Content-Type', 'application/json');
  const response = await fetch(path, { ...options, headers, cache: 'no-store' });
  if (!response.ok) {
    let message = `${response.status} ${response.statusText}`;
    try {
      const body = await response.json();
      if (body.error) message = body.error;
    } catch (_) { /* ignore malformed error bodies */ }
    throw new Error(message);
  }
  return response;
}

async function loadReport() {
  setBusy(true, '集計中');
  clearError();
  try {
    const response = await api(`/api/report?${currentQuery()}`);
    state.report = await response.json();
    renderReport();
  } catch (error) {
    showError(`レポート取得に失敗しました: ${error.message}`);
    setScanStatus('取得失敗', error.message);
  } finally {
    setBusy(false);
  }
}

async function rescan() {
  setBusy(true, '再解析中');
  clearError();
  try {
    const response = await api(`/api/rescan?${currentQuery()}`, { method: 'POST' });
    state.report = await response.json();
    renderReport();
  } catch (error) {
    showError(`再解析に失敗しました: ${error.message}`);
    setScanStatus('再解析失敗', error.message);
  } finally {
    setBusy(false);
  }
}

async function downloadReport(path, filename) {
  setBusy(true, '書き出し中');
  clearError();
  try {
    const response = await api(`${path}?${currentQuery()}`);
    const blob = await response.blob();
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement('a');
    anchor.href = url;
    anchor.download = filename;
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  } catch (error) {
    showError(`書き出しに失敗しました: ${error.message}`);
  } finally {
    setBusy(false);
  }
}

async function shutdownApp() {
  setBusy(true, '終了中');
  try {
    await api('/api/shutdown', { method: 'POST' });
    document.body.innerHTML = '<main class="empty-state" style="margin:8vh auto;max-width:720px"><div class="empty-icon">&gt;_</div><h2>CodexScopeを終了しました</h2><p>このタブを閉じてください。</p></main>';
  } catch (error) {
    showError(`終了処理に失敗しました: ${error.message}`);
    setBusy(false);
  }
}

function setBusy(busy, label = '') {
  [elements.rescanButton, elements.exportJsonButton, elements.exportCsvButton, elements.shutdownButton].forEach((button) => {
    button.disabled = busy;
  });
  elements.rescanButton.textContent = busy ? (label || '処理中') : '再解析';
}

function renderReport() {
  const report = state.report;
  if (!report) return;
  const summary = report.summary;
  const diagnostics = report.diagnostics;
  const hasData = summary.sessionCount > 0;
  elements.dashboard.hidden = !hasData;
  elements.emptyState.hidden = hasData;
  document.body.classList.toggle('publication-mode', report.redacted);

  setScanStatus(
    diagnostics.parseWarnings > 0 ? '解析完了（警告あり）' : '解析完了',
    `${formatInteger(summary.dataFiles)} files · ${formatDuration(diagnostics.scanDurationMs)} · ${formatDateTime(report.generatedAt)}`,
  );
  elements.versionLabel.textContent = `CodexScope ${report.version || ''}`.trim();

  if (!hasData) {
    elements.emptyMessage.textContent = `${report.codexHome} に対象期間の rollout-*.jsonl が見つかりませんでした。`;
    return;
  }

  elements.totalTokens.textContent = formatTokens(summary.reportedTokens.totalTokens);
  elements.totalTokens.title = formatInteger(summary.reportedTokens.totalTokens);
  elements.totalTokensDetail.textContent = `${formatInteger(summary.reportedSessionCount)} / ${formatInteger(summary.sessionCount)} セッションでtoken_countを確認`;
  elements.userTokens.textContent = formatTokens(summary.userTokens.totalTokens);
  elements.userSessions.textContent = `${formatInteger(summary.userSessionCount)} user threads`;
  elements.reviewTokens.textContent = formatTokens(summary.autoReviewTokens.totalTokens);
  elements.reviewSessions.textContent = `${formatInteger(summary.autoReviewSessionCount)} guardian threads`;
  elements.reviewRatio.textContent = formatPercent(summary.autoReviewRatio);
  elements.reviewCount.textContent = formatInteger(summary.guardianReviews);
  elements.reviewOutcomes.textContent = `承認 ${formatInteger(summary.guardianApproved)} · 拒否 ${formatInteger(summary.guardianDenied)} · Timeout ${formatInteger(summary.guardianTimedOut)}`;
  elements.compactions.textContent = formatInteger(summary.compactions);
  const coverage = summary.sessionCount ? summary.reportedSessionCount / summary.sessionCount : 0;
  elements.coverage.textContent = `計測カバレッジ ${formatPercent(coverage)}${summary.estimatedTokenFloor ? ` · 推定下限 ${formatTokens(summary.estimatedTokenFloor)}` : ''}`;

  elements.inputTokens.textContent = formatTokens(summary.reportedTokens.inputTokens);
  elements.cachedTokens.textContent = formatTokens(summary.reportedTokens.cachedInputTokens);
  elements.outputTokens.textContent = formatTokens(summary.reportedTokens.outputTokens);
  elements.reasoningTokens.textContent = formatTokens(summary.reportedTokens.reasoningOutputTokens);

  if (summary.guardianReviews > 0 && summary.autoReviewTokens.totalTokens === 0) {
    elements.reviewSessions.textContent += ' · token_count未確認';
  }

  elements.codexHome.textContent = report.codexHome;
  renderChart();
  renderSessions();
  renderCommands();
  renderDiagnostics();
  renderMethodology();
}

function renderSessions() {
  if (!state.report) return;
  const query = elements.sessionSearch.value.trim().toLocaleLowerCase('ja');
  let sessions = state.report.sessions.filter((session) => {
    if (!query) return true;
    return [session.title, session.cwd, session.model, session.category, session.id]
      .filter(Boolean).join(' ').toLocaleLowerCase('ja').includes(query);
  });
  sessions = sessions.slice().sort(sessionComparator(state.sessionSort.key, state.sessionSort.direction));
  elements.sessionRows.replaceChildren();

  for (const session of sessions) {
    const row = document.createElement('tr');
    const titleCell = document.createElement('td');
    const title = document.createElement('div');
    title.className = 'session-title';
    title.textContent = session.title || session.id;
    title.title = session.title || session.id;
    const path = document.createElement('div');
    path.className = 'session-path';
    path.textContent = session.cwd || `${session.model || 'model unknown'} · ${session.id}`;
    path.title = path.textContent;
    titleCell.append(title, path);
    row.appendChild(titleCell);

    row.appendChild(cellWithPill(categoryLabel(session.category), session.category));
    row.appendChild(numberCell(session.usage.totalTokens, formatTokens));
    row.appendChild(numberCell(session.reviewUsage.totalTokens, (n) => n ? formatTokens(n) : '—'));
    row.appendChild(numberCell(session.category === 'user' ? session.reviewRatio : null, (n) => n === null ? '—' : formatPercent(n)));
    row.appendChild(numberCell(session.reviewCount, formatInteger));

    const updatedCell = document.createElement('td');
    updatedCell.textContent = formatDate(session.updatedAt);
    updatedCell.title = formatDateTime(session.updatedAt);
    row.appendChild(updatedCell);
    elements.sessionRows.appendChild(row);
  }
  elements.sessionTableNote.textContent = `${formatInteger(sessions.length)} / ${formatInteger(state.report.sessions.length)} セッション表示。Auto-review列は parent_thread_id で親スレッドへ帰属。`;
}

function updateSort(key) {
  if (state.sessionSort.key === key) {
    state.sessionSort.direction = state.sessionSort.direction === 'asc' ? 'desc' : 'asc';
  } else {
    state.sessionSort.key = key;
    state.sessionSort.direction = ['title', 'category'].includes(key) ? 'asc' : 'desc';
  }
  renderSessions();
}

function sessionComparator(key, direction) {
  const sign = direction === 'asc' ? 1 : -1;
  return (a, b) => {
    const values = {
      title: [a.title || '', b.title || ''],
      category: [a.category || '', b.category || ''],
      usage: [a.usage.totalTokens || 0, b.usage.totalTokens || 0],
      review: [a.reviewUsage.totalTokens || 0, b.reviewUsage.totalTokens || 0],
      ratio: [a.reviewRatio || 0, b.reviewRatio || 0],
      reviews: [a.reviewCount || 0, b.reviewCount || 0],
      updated: [Date.parse(a.updatedAt) || 0, Date.parse(b.updatedAt) || 0],
    }[key] || [0, 0];
    if (typeof values[0] === 'string') return values[0].localeCompare(values[1], 'ja') * sign;
    return (values[0] - values[1]) * sign;
  };
}

function renderCommands() {
  const commands = state.report.commands || [];
  elements.commandRows.replaceChildren();
  elements.commandEmpty.hidden = commands.length > 0;
  for (const command of commands) {
    const row = document.createElement('tr');
    const signature = document.createElement('td');
    const code = document.createElement('code');
    code.textContent = command.signature;
    code.title = command.reason;
    signature.appendChild(code);
    row.appendChild(signature);
    row.appendChild(numberCell(command.count, formatInteger));
    row.appendChild(numberCell(command.approved, formatInteger));
    row.appendChild(numberCell(command.denied, formatInteger));
    row.appendChild(cellWithPill(riskLabel(command.riskClass), command.riskClass));
    const recommendation = document.createElement('td');
    recommendation.className = 'recommendation';
    recommendation.textContent = command.recommendation;
    recommendation.title = command.reason;
    row.appendChild(recommendation);
    elements.commandRows.appendChild(row);
  }
}

function renderDiagnostics() {
  const d = state.report.diagnostics;
  const items = [
    ['Active JSONL', d.sessionFiles],
    ['Archived JSONL', d.archivedFiles],
    ['Index rows', d.sessionIndexRows],
    ['Data size', formatBytes(d.totalBytes)],
    ['Parse warnings', d.parseWarnings],
    ['Counter resets', d.counterResets],
  ];
  elements.diagnosticGrid.replaceChildren();
  for (const [label, value] of items) {
    const box = document.createElement('div');
    box.className = 'diagnostic-item';
    const caption = document.createElement('span');
    caption.textContent = label;
    const strong = document.createElement('strong');
    strong.textContent = typeof value === 'number' ? formatInteger(value) : value;
    box.append(caption, strong);
    elements.diagnosticGrid.appendChild(box);
  }

  elements.sqliteList.replaceChildren();
  for (const db of d.sqliteFiles || []) {
    const row = document.createElement('div');
    row.className = 'sqlite-row';
    row.appendChild(textDiv(db.name, 'sqlite-name'));
    row.appendChild(textDiv(db.kind.toUpperCase(), 'sqlite-meta'));
    row.appendChild(textDiv(formatBytes(db.size), 'sqlite-meta'));
    row.appendChild(textDiv(db.headerOk ? 'SQLite header OK' : 'Header未確認', db.headerOk ? 'health-ok' : 'health-warn'));
    row.appendChild(textDiv(db.walPresent ? `WAL ${formatBytes(db.walSize)} · ~${formatInteger(db.estimatedWalFrames)} frames` : 'WALなし', 'sqlite-meta'));
    elements.sqliteList.appendChild(row);
  }
  if (!(d.sqliteFiles || []).length) {
    elements.sqliteList.appendChild(textDiv('state/log SQLiteファイルは検出されませんでした。利用量解析はJSONLのみで継続できます。', 'panel-note'));
  }
}

function renderMethodology() {
  elements.methodologyList.replaceChildren();
  for (const item of state.report.methodology || []) {
    const li = document.createElement('li');
    li.textContent = item;
    elements.methodologyList.appendChild(li);
  }
}

function renderChart() {
  if (!state.report || !elements.dailyChart) return;
  const data = state.report.daily || [];
  const canvas = elements.dailyChart;
  const rect = canvas.getBoundingClientRect();
  const dpr = Math.max(1, window.devicePixelRatio || 1);
  canvas.width = Math.max(1, Math.round(rect.width * dpr));
  canvas.height = Math.max(1, Math.round(rect.height * dpr));
  const ctx = canvas.getContext('2d');
  ctx.scale(dpr, dpr);
  ctx.clearRect(0, 0, rect.width, rect.height);

  const css = getComputedStyle(document.documentElement);
  const colors = {
    line: css.getPropertyValue('--line').trim(),
    muted: css.getPropertyValue('--faint').trim(),
    user: css.getPropertyValue('--accent-strong').trim(),
    review: css.getPropertyValue('--review').trim(),
    subagent: css.getPropertyValue('--subagent').trim(),
  };
  const pad = { left: 58, right: 14, top: 14, bottom: 32 };
  const width = Math.max(1, rect.width - pad.left - pad.right);
  const height = Math.max(1, rect.height - pad.top - pad.bottom);
  const totals = data.map((d) => (d.user.totalTokens || 0) + (d.autoReview.totalTokens || 0) + (d.subagent.totalTokens || 0));
  const rawMax = Math.max(1, ...totals);
  const max = niceMax(rawMax);

  ctx.font = '11px "Segoe UI", sans-serif';
  ctx.textBaseline = 'middle';
  ctx.lineWidth = 1;
  for (let i = 0; i <= 4; i++) {
    const y = pad.top + (height * i / 4);
    ctx.strokeStyle = colors.line;
    ctx.beginPath();
    ctx.moveTo(pad.left, y);
    ctx.lineTo(pad.left + width, y);
    ctx.stroke();
    ctx.fillStyle = colors.muted;
    ctx.textAlign = 'right';
    ctx.fillText(formatTokens(max * (1 - i / 4)), pad.left - 9, y);
  }

  if (!data.length) {
    ctx.fillStyle = colors.muted;
    ctx.textAlign = 'center';
    ctx.fillText('対象期間のtoken_countはありません', pad.left + width / 2, pad.top + height / 2);
    state.chartGeometry = null;
    return;
  }

  const slot = width / data.length;
  const barWidth = Math.max(1, Math.min(22, slot * 0.72));
  data.forEach((day, index) => {
    const x = pad.left + slot * index + (slot - barWidth) / 2;
    let y = pad.top + height;
    const parts = [
      [day.user.totalTokens || 0, colors.user],
      [day.autoReview.totalTokens || 0, colors.review],
      [day.subagent.totalTokens || 0, colors.subagent],
    ];
    for (const [value, color] of parts) {
      const h = height * value / max;
      y -= h;
      if (h > 0) {
        ctx.fillStyle = color;
        ctx.fillRect(x, y, barWidth, Math.max(1, h));
      }
    }
  });

  const labelCount = Math.min(6, data.length);
  ctx.fillStyle = colors.muted;
  ctx.textAlign = 'center';
  ctx.textBaseline = 'top';
  const used = new Set();
  for (let i = 0; i < labelCount; i++) {
    const index = labelCount === 1 ? 0 : Math.round(i * (data.length - 1) / (labelCount - 1));
    if (used.has(index)) continue;
    used.add(index);
    const x = pad.left + slot * index + slot / 2;
    ctx.fillText(shortDate(data[index].date), x, pad.top + height + 9);
  }
  state.chartGeometry = { pad, width, height, slot, data };
}

function showChartTooltip(event) {
  const g = state.chartGeometry;
  if (!g) return;
  const rect = elements.dailyChart.getBoundingClientRect();
  const x = event.clientX - rect.left;
  const index = Math.floor((x - g.pad.left) / g.slot);
  if (index < 0 || index >= g.data.length) {
    elements.chartTooltip.hidden = true;
    return;
  }
  const day = g.data[index];
  const total = day.user.totalTokens + day.autoReview.totalTokens + day.subagent.totalTokens;
  elements.chartTooltip.replaceChildren(
    strongLine(formatLongDate(day.date)),
    textDiv(`合計 ${formatInteger(total)}`),
    textDiv(`通常 ${formatInteger(day.user.totalTokens)}`),
    textDiv(`Auto-review ${formatInteger(day.autoReview.totalTokens)}`),
    textDiv(`その他Subagent ${formatInteger(day.subagent.totalTokens)}`),
  );
  elements.chartTooltip.hidden = false;
  const tooltipWidth = 190;
  const left = Math.min(rect.width - tooltipWidth - 6, Math.max(6, x + 12));
  const top = Math.max(4, event.clientY - rect.top - 72);
  elements.chartTooltip.style.left = `${left}px`;
  elements.chartTooltip.style.top = `${top}px`;
}

function cellWithPill(label, className) {
  const td = document.createElement('td');
  const pill = document.createElement('span');
  pill.className = `pill ${className || ''}`;
  pill.textContent = label;
  td.appendChild(pill);
  return td;
}

function numberCell(value, formatter) {
  const td = document.createElement('td');
  td.className = 'number';
  td.textContent = formatter(value);
  if (typeof value === 'number') td.title = Number.isInteger(value) ? formatInteger(value) : String(value);
  return td;
}

function textDiv(text, className = '') {
  const div = document.createElement('div');
  if (className) div.className = className;
  div.textContent = text;
  return div;
}

function strongLine(text) {
  const div = document.createElement('strong');
  div.style.display = 'block';
  div.style.marginBottom = '.25rem';
  div.textContent = text;
  return div;
}

function categoryLabel(category) {
  return { user: '通常', auto_review: 'Auto-review', subagent: 'Subagent' }[category] || category || '不明';
}

function riskLabel(risk) {
  return {
    read_only: '読み取り', test: 'テスト', build: 'ビルド', write: '変更', network: 'Network/Admin',
    destructive: '破壊的', shell: 'Shell', external: '外部Tool', unknown: '未分類',
  }[risk] || risk;
}

function formatTokens(value) {
  const n = Number(value || 0);
  const abs = Math.abs(n);
  if (abs >= 1e9) return `${trimNumber(n / 1e9)}B`;
  if (abs >= 1e6) return `${trimNumber(n / 1e6)}M`;
  if (abs >= 1e3) return `${trimNumber(n / 1e3)}K`;
  return formatInteger(Math.round(n));
}

function trimNumber(value) {
  const digits = Math.abs(value) >= 100 ? 0 : Math.abs(value) >= 10 ? 1 : 2;
  return value.toFixed(digits).replace(/\.0+$/, '').replace(/(\.\d*?)0+$/, '$1');
}

function formatInteger(value) {
  return new Intl.NumberFormat('ja-JP').format(Number(value || 0));
}

function formatPercent(value) {
  return new Intl.NumberFormat('ja-JP', { style: 'percent', maximumFractionDigits: 1 }).format(Number(value || 0));
}

function formatBytes(value) {
  const n = Number(value || 0);
  if (n >= 1024 ** 3) return `${trimNumber(n / 1024 ** 3)} GiB`;
  if (n >= 1024 ** 2) return `${trimNumber(n / 1024 ** 2)} MiB`;
  if (n >= 1024) return `${trimNumber(n / 1024)} KiB`;
  return `${formatInteger(n)} B`;
}

function formatDuration(ms) {
  const n = Number(ms || 0);
  if (n < 1000) return `${formatInteger(n)} ms`;
  return `${trimNumber(n / 1000)} s`;
}

function formatDate(value) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '—';
  return new Intl.DateTimeFormat('ja-JP', { month: 'short', day: 'numeric' }).format(date);
}

function formatDateTime(value) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '—';
  return new Intl.DateTimeFormat('ja-JP', { year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit' }).format(date);
}

function shortDate(value) {
  const parts = value.split('-');
  return parts.length === 3 ? `${Number(parts[1])}/${Number(parts[2])}` : value;
}

function formatLongDate(value) {
  const date = new Date(`${value}T00:00:00`);
  if (Number.isNaN(date.getTime())) return value;
  return new Intl.DateTimeFormat('ja-JP', { year: 'numeric', month: 'long', day: 'numeric' }).format(date);
}

function niceMax(value) {
  if (value <= 0) return 1;
  const exponent = Math.floor(Math.log10(value));
  const base = 10 ** exponent;
  const fraction = value / base;
  const nice = fraction <= 1 ? 1 : fraction <= 2 ? 2 : fraction <= 5 ? 5 : 10;
  return nice * base;
}

function setScanStatus(title, meta) {
  elements.scanStatus.textContent = title;
  elements.scanMeta.textContent = meta;
}

function showError(message) {
  elements.errorBanner.textContent = message;
  elements.errorBanner.hidden = false;
}

function clearError() {
  elements.errorBanner.hidden = true;
  elements.errorBanner.textContent = '';
}

function debounce(fn, delay) {
  let timer;
  return (...args) => {
    clearTimeout(timer);
    timer = setTimeout(() => fn(...args), delay);
  };
}
