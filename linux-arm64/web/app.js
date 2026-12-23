/* CampusGuard 本地管理面板 — 原生 ES6+ JavaScript，无外部依赖 */
(function () {
  'use strict';

  var API_BASE = '/api/v1';
  var STATUS_POLL_MS = 3000;
  var LOG_POLL_MS = 5000;
  var MAX_LOG_LIMIT = 1000;
  var MODES = ['wired', 'SZTU', 'SZTU-student'];

  /* ---------- 全局状态 ---------- */

  var csrfToken = '';
  var statusData = null;
  var statusEpoch = 0;
  var statusReqSeq = 0;
  var statusPolling = false;
  var statusLastErrorCode = null;
  var lastStatusReceivedAt = null;
  var serverClockOffset = 0; // server_time - Date.now()

  var configData = null;
  var configLoaded = false;

  var interfacesData = [];
  var interfacesLoaded = false;

  var logsData = null;
  var logsLoaded = false;
  var logsEpoch = 0;
  var logsReqSeq = 0;
  var logsLimit = 200;
  var logsManualPending = 0;

  var locks = {
    status: false,
    check: false,
    pauseResume: false,
    save: false,
    clear: false,
    interfaces: false,
    logs: false
  };

  function $(id) {
    return document.getElementById(id);
  }

  /* ---------- 工具函数 ---------- */

  function pad2(n) {
    return n < 10 ? '0' + n : String(n);
  }

  function fmtTime(iso) {
    if (!iso) return '—';
    var d = new Date(iso);
    if (Number.isNaN(d.getTime())) return String(iso);
    return d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate()) + ' ' +
      pad2(d.getHours()) + ':' + pad2(d.getMinutes()) + ':' + pad2(d.getSeconds());
  }

  function fmtClock(d) {
    if (!(d instanceof Date) || Number.isNaN(d.getTime())) return '—';
    return pad2(d.getHours()) + ':' + pad2(d.getMinutes()) + ':' + pad2(d.getSeconds());
  }

  function fmtBytes(n) {
    if (typeof n !== 'number' || !isFinite(n) || n < 0) return '—';
    if (n < 1024) return n + ' B';
    return (n / 1024).toFixed(1) + ' KiB';
  }

  function getCookie(name) {
    var parts = document.cookie ? document.cookie.split('; ') : [];
    for (var i = 0; i < parts.length; i++) {
      var idx = parts[i].indexOf('=');
      var k = idx >= 0 ? parts[i].slice(0, idx) : parts[i];
      if (k === name) {
        try {
          return decodeURIComponent(idx >= 0 ? parts[i].slice(idx + 1) : '');
        } catch (e) {
          return idx >= 0 ? parts[i].slice(idx + 1) : '';
        }
      }
    }
    return '';
  }

  function modeLabel(mode) {
    if (mode === 'wired') return '有线网络';
    if (mode === 'SZTU') return 'SZTU';
    if (mode === 'SZTU-student') return 'SZTU-student';
    return mode || '—';
  }

  function outcomeLabel(outcome) {
    if (outcome === 'online') return '在线';
    if (outcome === 'login_success') return '登录成功';
    if (outcome === 'skip') return '已跳过';
    if (outcome === 'failure') return '失败';
    return outcome || '未知';
  }

  function pauseKindLabel(kind) {
    if (kind === 'manual') return '手动暂停';
    if (kind === 'auto_failures') return '连续失败自动暂停';
    if (kind === 'credential') return '凭据异常自动暂停';
    return '已暂停';
  }

  function ssidErrorLabel(code) {
    if (code === 'permission_denied') return '权限不足';
    if (code === 'not_connected') return '未连接 Wi-Fi';
    if (code === 'tool_unavailable') return '缺少 iw/nmcli 工具';
    if (code === 'timeout') return '读取超时';
    return '未知错误';
  }

  /* ---------- API 客户端 ---------- */

  class ApiError extends Error {
    constructor(code, message, details, status) {
      super(message || '请求失败');
      this.name = 'ApiError';
      this.code = code || 'ERROR';
      this.details = details || {};
      this.status = status || 0;
    }
  }

  async function apiRequest(method, path, body) {
    var isWrite = method !== 'GET';
    var headers = { 'Accept': 'application/json' };
    var opts = {
      method: method,
      headers: headers,
      credentials: 'same-origin',
      cache: 'no-store'
    };
    if (isWrite) {
      headers['Content-Type'] = 'application/json';
      var token = csrfToken || getCookie('cg_csrf');
      if (token) headers['X-CSRF-Token'] = token;
      opts.body = JSON.stringify(body === undefined || body === null ? {} : body);
    }

    var timer = null;
    if (typeof AbortController !== 'undefined') {
      var controller = new AbortController();
      opts.signal = controller.signal;
      timer = setTimeout(function () { controller.abort(); }, isWrite ? 60000 : 10000);
    }

    var res;
    var text;
    try {
      res = await fetch(API_BASE + path, opts);
      text = await res.text();
    } catch (e) {
      var aborted = !!(e && e.name === 'AbortError');
      throw new ApiError(
        aborted ? 'TIMEOUT' : 'NETWORK_ERROR',
        aborted ? '请求超时，请稍后重试' : '无法连接守护进程，请确认服务正在运行',
        {},
        0
      );
    } finally {
      if (timer) clearTimeout(timer);
    }

    var data = null;
    if (text) {
      try {
        data = JSON.parse(text);
      } catch (e2) {
        data = null;
      }
    }
    if (!res.ok) {
      var errObj = (data && data.error) ? data.error : {};
      throw new ApiError(
        errObj.code || ('HTTP_' + res.status),
        errObj.message || ('请求失败（HTTP ' + res.status + '）'),
        errObj.details || {},
        res.status
      );
    }
    return data;
  }

  /* ---------- Toast ---------- */

  function toast(type, title, detail) {
    var region = $('toastRegion');
    if (!region) return;
    var node = document.createElement('div');
    node.className = 'toast toast-' + (type || 'info');
    node.setAttribute('role', type === 'error' ? 'alert' : 'status');

    var icon = document.createElement('span');
    icon.className = 'toast-icon';
    icon.setAttribute('aria-hidden', 'true');
    icon.textContent = type === 'success' ? '✓' : (type === 'info' ? 'i' : '!');

    var content = document.createElement('div');
    content.className = 'toast-content';
    var titleEl = document.createElement('div');
    titleEl.className = 'toast-title';
    titleEl.textContent = title || '';
    content.appendChild(titleEl);
    if (detail) {
      var detailEl = document.createElement('p');
      detailEl.className = 'toast-detail';
      detailEl.textContent = detail;
      content.appendChild(detailEl);
    }

    var closeBtn = document.createElement('button');
    closeBtn.type = 'button';
    closeBtn.className = 'toast-close';
    closeBtn.setAttribute('aria-label', '关闭提示');
    closeBtn.textContent = '×';

    node.appendChild(icon);
    node.appendChild(content);
    node.appendChild(closeBtn);
    region.appendChild(node);

    while (region.children.length > 4) {
      region.removeChild(region.firstElementChild);
    }

    var removeTimer = setTimeout(dismiss, type === 'error' ? 8000 : 5000);
    closeBtn.addEventListener('click', dismiss);

    function dismiss() {
      clearTimeout(removeTimer);
      if (!node.parentNode) return;
      node.classList.add('is-leaving');
      setTimeout(function () {
        if (node.parentNode) node.parentNode.removeChild(node);
      }, 200);
    }
  }

  function showOutcomeToast(result, opts) {
    if (!result) return;
    var prefix = (opts && opts.prefix) || '';
    var outcome = result.outcome;
    var type = 'info';
    var title = '检测完成';
    if (outcome === 'online') {
      type = 'success';
      title = '已在线，无需登录';
    } else if (outcome === 'login_success') {
      type = 'success';
      title = '登录成功';
    } else if (outcome === 'skip') {
      type = 'info';
      title = '已跳过登录';
    } else if (outcome === 'failure') {
      type = 'error';
      title = '检测失败';
    }
    var detail = result.message || '';
    var bits = [];
    if (result.reason_code) bits.push(result.reason_code);
    if (typeof result.duration_ms === 'number') bits.push('耗时 ' + result.duration_ms + ' ms');
    if (bits.length) detail += (detail ? ' · ' : '') + bits.join(' · ');
    toast(type, prefix + title, detail);
  }

  function handleActionError(err, actionName) {
    var code = (err && err.code) ? err.code : 'ERROR';
    var message = (err && err.message) ? err.message : '请求失败，请稍后重试';
    var title = (actionName || '操作') + '失败';
    var detail = message;

    if (code === 'PAUSED') {
      title = '当前已暂停';
      detail = message || '当前已暂停，请先恢复后再执行检测';
    } else if (code === 'NOT_CONFIGURED') {
      title = '尚未配置';
      detail = message || '尚未保存配置，请先完成网络与账号配置';
    } else if (code === 'CSRF_FAILED') {
      title = '安全校验失败';
      detail = '页面安全令牌可能已过期，正在刷新状态，请稍后重试。';
    } else if (code === 'CHECK_TIMEOUT') {
      title = '检测繁忙';
      detail = message || '等待正在进行的检测超时，请稍后重试';
    } else if (code === 'STATE_WRITE_FAILED') {
      title = '状态保存失败';
    }
    if (detail.indexOf(code) === -1) detail += '（' + code + '）';
    toast('error', title, detail);

    if (code === 'CSRF_FAILED' || code === 'PAUSED' || code === 'NOT_CONFIGURED') {
      fetchStatus({ silent: true });
    }
  }

  /* ---------- 按钮 / 控件状态 ---------- */

  function setBtnState(btn, state) {
    if (!btn) return;
    btn.disabled = !!state.disabled;
    btn.classList.toggle('is-busy', !!state.busy);
    btn.setAttribute('aria-busy', state.busy ? 'true' : 'false');
  }

  function refreshControls() {
    var hasStatus = !!statusData;

    setBtnState($('refreshStatusBtn'), { disabled: locks.status, busy: locks.status });
    setBtnState($('checkBtn'), {
      disabled: locks.check || locks.pauseResume || !hasStatus,
      busy: locks.check
    });
    setBtnState($('pauseResumeBtn'), {
      disabled: locks.pauseResume || locks.check || !hasStatus,
      busy: locks.pauseResume
    });

    var sw = $('autoReconnectToggle');
    if (sw) {
      sw.disabled = locks.pauseResume || locks.check || !hasStatus || !statusData.configured;
      sw.setAttribute('aria-busy', locks.pauseResume ? 'true' : 'false');
    }

    var formDisabled = locks.save || !configLoaded || locks.interfaces;
    setBtnState($('saveAndLoginBtn'), { disabled: formDisabled, busy: locks.save });
    setBtnState($('saveBtn'), { disabled: formDisabled, busy: locks.save });
    setBtnState($('refreshIfacesBtn'), { disabled: locks.interfaces, busy: locks.interfaces });
    setBtnState($('clearBtn'), { disabled: locks.clear, busy: locks.clear });
    setBtnState($('refreshLogsBtn'), { disabled: locks.logs, busy: locks.logs });

    var lm = $('loadMoreLogsBtn');
    if (lm) {
      var canMore = !!(logsData && logsData.has_more && (logsData.limit || logsLimit) < MAX_LOG_LIMIT);
      setBtnState(lm, { disabled: locks.logs || !canMore, busy: false });
      lm.hidden = !canMore;
    }
  }

  /* ---------- 状态读取与渲染 ---------- */

  async function fetchStatus(opts) {
    var silent = !!(opts && opts.silent);
    var fromPoll = !!(opts && opts.fromPoll);
    if (fromPoll && statusPolling) return;

    var epoch = statusEpoch;
    var reqId = ++statusReqSeq;
    if (fromPoll) statusPolling = true;
    if (!silent) {
      locks.status = true;
      refreshControls();
    }
    try {
      var data = await apiRequest('GET', '/status');
      if (epoch === statusEpoch && reqId === statusReqSeq) {
        applyStatus(data);
      }
    } catch (err) {
      if (epoch === statusEpoch && reqId === statusReqSeq) {
        handleStatusFailure(err, silent);
      }
    } finally {
      if (fromPoll) statusPolling = false;
      if (!silent) {
        locks.status = false;
        refreshControls();
      }
    }
  }

  function applyStatus(data, opts) {
    if (!data) return;
    if (opts && opts.invalidate) statusEpoch++;
    statusData = data;
    statusLastErrorCode = null;

    var serverMs = Date.parse(data.server_time);
    if (!Number.isNaN(serverMs)) {
      serverClockOffset = serverMs - Date.now();
    }
    if (data.csrf_token) csrfToken = data.csrf_token;

    lastStatusReceivedAt = new Date();
    $('statusAlert').hidden = true;
    $('liveIndicator').classList.remove('is-stale');
    updateStatusUpdatedText();
    renderStatus();
  }

  function updateStatusUpdatedText() {
    var el = $('statusUpdated');
    if (!el) return;
    if (!lastStatusReceivedAt) {
      el.textContent = '正在获取状态…';
      return;
    }
    el.textContent = '最后更新 ' + fmtClock(lastStatusReceivedAt) + ' · 每 ' + (STATUS_POLL_MS / 1000) + ' 秒自动刷新';
  }

  function handleStatusFailure(err, silent) {
    var code = (err && err.code) ? err.code : 'NETWORK_ERROR';
    var msg = (err && err.message) ? err.message : '无法连接守护进程';

    $('statusAlert').hidden = false;
    $('statusAlertText').textContent = msg + '。请确认守护进程 campusguard serve 正在运行，页面会自动重试。';
    $('liveIndicator').classList.add('is-stale');
    $('statusUpdated').textContent = '状态获取失败 · ' + fmtClock(new Date());

    if (!statusData) {
      var sb = $('stateBadge');
      sb.classList.remove('is-loading', 'is-running', 'is-paused', 'is-unconfigured');
      sb.classList.add('is-down');
      $('stateText').textContent = '连接失败';

      var ob = $('onlineBadge');
      ob.classList.remove('is-loading', 'is-online', 'is-offline');
      ob.classList.add('is-unknown');
      $('onlineText').textContent = '在线状态未知';

      $('checkingBadge').hidden = true;
      $('statusSummary').textContent = '无法连接守护进程，请确认服务已启动。';
      $('resultMessage').textContent = '—';
      refreshControls();
    }

    if (statusLastErrorCode !== code) {
      statusLastErrorCode = code;
      if (!silent || !statusData) {
        toast('error', '无法获取状态', msg);
      }
    }
  }

  function buildSummary(s) {
    if (s.state === 'UNCONFIGURED') {
      return '尚未完成配置，守护进程保持空闲，不会发起任何登录请求。请在下方填写网络与账号信息并保存。';
    }
    if (s.state === 'PAUSED') {
      var p = s.pause || {};
      var extra = p.kind === 'credential'
        ? '请先处理凭据问题（例如修改校园网密码并重新保存），再恢复检测。'
        : '恢复后会立即执行一轮检测。';
      return '自动检测与登录已暂停' + (p.reason ? '：' + p.reason : '') + '。' + extra;
    }
    if (s.checking) return '正在执行一轮检测，请稍候…';
    if (s.online === true) return '当前网络在线，守护进程会按间隔持续确认在线状态。';
    if (s.online === false) return '当前处于离线状态，下一轮检测时将按安全校验流程尝试自动登录。';
    return '守护进程运行中，等待首次检测结果。';
  }

  function renderStatus() {
    var s = statusData;
    if (!s) return;

    $('appVersion').textContent = s.version ? 'v' + s.version : 'v—';
    var footer = $('footerVersion');
    if (footer) footer.textContent = s.version ? 'CampusGuard v' + s.version : 'CampusGuard';

    // 运行态徽章
    var state = s.state || 'UNCONFIGURED';
    var stateBadge = $('stateBadge');
    stateBadge.classList.remove('is-loading', 'is-running', 'is-paused', 'is-unconfigured', 'is-down');
    if (state === 'RUNNING') {
      stateBadge.classList.add('is-running');
      $('stateText').textContent = '运行中';
    } else if (state === 'PAUSED') {
      stateBadge.classList.add('is-paused');
      $('stateText').textContent = '已暂停';
    } else {
      stateBadge.classList.add('is-unconfigured');
      $('stateText').textContent = '未配置';
    }

    // 在线状态徽章
    var onlineBadge = $('onlineBadge');
    onlineBadge.classList.remove('is-loading', 'is-online', 'is-offline', 'is-unknown');
    if (s.online === true) {
      onlineBadge.classList.add('is-online');
      $('onlineText').textContent = '在线';
    } else if (s.online === false) {
      onlineBadge.classList.add('is-offline');
      $('onlineText').textContent = '离线';
    } else {
      onlineBadge.classList.add('is-unknown');
      $('onlineText').textContent = '在线状态未知';
    }

    $('checkingBadge').hidden = !s.checking;
    $('statusSummary').textContent = buildSummary(s);

    // 暂停横幅
    var paused = !!(s.paused || state === 'PAUSED');
    var pb = $('pauseBanner');
    if (paused) {
      var p = s.pause || {};
      pb.hidden = false;
      pb.classList.toggle('is-danger', p.kind === 'credential');
      $('pauseTitle').textContent = pauseKindLabel(p.kind);
      var desc = p.reason || '自动检测与登录已停止，直到恢复。';
      if (p.kind === 'credential') {
        desc += ' 请修改校园网密码后重新保存配置，再点击“恢复自动检测”。';
      }
      $('pauseDesc').textContent = desc;
      $('pauseMeta').textContent = '原因码 ' + (p.reason_code || '—') + (p.at ? ' · 暂停于 ' + fmtTime(p.at) : '');
    } else {
      pb.hidden = true;
    }

    // 最近一次检测结果
    var r = s.last_result;
    var box = $('resultBox');
    box.classList.remove('outcome-online', 'outcome-login_success', 'outcome-skip', 'outcome-failure', 'outcome-none');
    var chip = $('resultOutcome');
    chip.className = 'outcome-chip';
    var meta = $('resultMeta');
    meta.textContent = '';
    if (r && r.outcome) {
      var safeOutcome = (r.outcome === 'online' || r.outcome === 'login_success' || r.outcome === 'skip' || r.outcome === 'failure') ? r.outcome : 'none';
      box.classList.add('outcome-' + safeOutcome);
      chip.classList.add('is-' + safeOutcome);
      chip.textContent = outcomeLabel(r.outcome);
      $('resultTime').textContent = fmtTime(r.at || s.last_check_at);
      $('resultMessage').textContent = r.message || '—';
      if (r.reason_code) {
        var codeChip = document.createElement('span');
        codeChip.className = 'code-chip';
        codeChip.textContent = r.reason_code;
        meta.appendChild(codeChip);
      }
      if (typeof r.duration_ms === 'number') {
        var dur = document.createElement('span');
        dur.textContent = '耗时 ' + r.duration_ms + ' ms';
        meta.appendChild(dur);
      }
    } else {
      box.classList.add('outcome-none');
      chip.textContent = '尚无结果';
      $('resultTime').textContent = '';
      $('resultMessage').textContent = s.configured
        ? '尚未执行过检测，等待下一轮自动检测。'
        : '尚未保存配置，守护进程处于空闲状态。';
    }

    // 元数据网格
    $('metaMode').textContent = s.network_mode ? modeLabel(s.network_mode) : (s.configured ? '—' : '未配置');
    $('metaIface').textContent = s.interface || '—';
    $('metaSsid').textContent = (s.current_ssid !== null && s.current_ssid !== undefined && s.current_ssid !== '') ? s.current_ssid : '—';
    $('metaUser').textContent = s.username || '—';
    $('metaBoundGw').textContent = s.bound_gateway || '—';
    $('metaCurrentGw').textContent = s.current_gateway || '—';

    var gwMismatch = !!(s.bound_gateway && s.current_gateway && s.bound_gateway !== s.current_gateway);
    $('gwMismatchTag').hidden = !gwMismatch;
    $('metaCurrentGw').classList.toggle('text-warn', gwMismatch);
    $('metaCurrentGwItem').classList.toggle('is-mismatch', gwMismatch);

    var ips = Array.isArray(s.current_ipv4) ? s.current_ipv4 : [];
    $('metaIp').textContent = ips.length ? ips.join(', ') : '—';
    $('metaPwd').textContent = s.password_saved ? '已保存' : '未保存';

    var threshold = (typeof s.failure_threshold === 'number' && s.failure_threshold > 0) ? s.failure_threshold : 3;
    var failures = Math.max(0, Math.min(threshold, Number(s.consecutive_failures) || 0));
    var dots = $('failureDots');
    dots.textContent = '';
    for (var i = 0; i < threshold; i++) {
      var dot = document.createElement('span');
      dot.className = 'fail-dot' + (i < failures ? ' is-on' : '');
      dots.appendChild(dot);
    }
    $('failureText').textContent = failures + ' / ' + threshold;
    var failuresEl = $('metaFailures');
    failuresEl.classList.toggle('text-warn', failures > 0 && failures < threshold);
    failuresEl.classList.toggle('text-danger', failures >= threshold);
    failuresEl.setAttribute('aria-label', '连续失败 ' + failures + ' 次，阈值 ' + threshold + ' 次');

    $('metaLastCheck').textContent = fmtTime(s.last_check_at);
    $('metaInterval').textContent = (s.interval_seconds !== null && s.interval_seconds !== undefined)
      ? s.interval_seconds + ' 秒'
      : '—';

    // 暂停/恢复按钮
    var prBtn = $('pauseResumeBtn');
    prBtn.classList.toggle('btn-ok', paused);
    prBtn.classList.toggle('btn-warn', !paused);
    $('pauseResumeLabel').textContent = paused ? '恢复自动检测' : '暂停自动检测';
    prBtn.setAttribute('aria-label', paused ? '恢复自动检测' : '暂停自动检测');

    tickCountdown();
    renderReconnectSwitch();
    refreshControls();
  }

  function renderReconnectSwitch() {
    var sw = $('autoReconnectToggle');
    if (!sw) return;
    var s = statusData;
    if (!s) {
      sw.setAttribute('aria-checked', 'false');
      return;
    }
    var paused = !!(s.paused || s.state === 'PAUSED');
    sw.setAttribute('aria-checked', paused ? 'false' : 'true');

    var hint;
    if (!s.configured) {
      hint = '尚未完成配置。保存并登录后，守护进程将按检测间隔自动重连。';
    } else if (paused) {
      hint = '当前已暂停' + (s.pause && s.pause.reason ? '：' + s.pause.reason : '') + '。开启后会立即恢复并检测一轮。';
    } else {
      hint = '运行中：每 ' + (s.interval_seconds || 30) + ' 秒自动检测一次，必要时自动登录。关闭将暂停自动检测。';
    }
    $('autoReconnectHint').textContent = hint;
  }

  function tickCountdown() {
    var el = $('metaNextCheck');
    if (!el) return;
    var s = statusData;
    if (!s || !s.next_check_at || s.state !== 'RUNNING') {
      el.textContent = '—';
      el.classList.remove('text-warn');
      return;
    }
    var target = Date.parse(s.next_check_at);
    if (Number.isNaN(target)) {
      el.textContent = '—';
      return;
    }
    var diff = target - (Date.now() + serverClockOffset);
    if (diff <= 0) {
      el.textContent = s.checking ? '检测中…' : '即将开始';
      el.classList.add('text-warn');
    } else {
      el.textContent = Math.ceil(diff / 1000) + ' 秒后';
      el.classList.remove('text-warn');
    }
  }

  /* ---------- 快捷操作 ---------- */

  async function doCheck() {
    if (locks.check || locks.pauseResume) return;
    locks.check = true;
    refreshControls();
    try {
      var res = await apiRequest('POST', '/check', {});
      if (res && res.result) {
        showOutcomeToast(res.result);
        if (res.coalesced) {
          toast('info', '已合并本次检测', '复用了正在进行的一轮检测结果，未额外发起登录。');
        }
        if (res.paused && res.pause && res.pause.kind && res.pause.kind !== 'manual' && res.result.outcome === 'failure') {
          toast('warn', '已自动暂停', res.pause.reason || '检测失败已触发自动暂停，请检查原因后恢复。');
        }
      }
      // 用响应先刷新界面，再拉取完整状态（含 next_check_at 等）
      if (statusData && res) {
        statusData.state = res.state !== undefined ? res.state : statusData.state;
        statusData.online = res.online !== undefined ? res.online : statusData.online;
        statusData.consecutive_failures = res.consecutive_failures !== undefined ? res.consecutive_failures : statusData.consecutive_failures;
        statusData.paused = !!res.paused;
        statusData.pause = res.pause || statusData.pause;
        if (res.result) {
          statusData.last_result = res.result;
          statusData.last_check_at = res.result.at || statusData.last_check_at;
        }
        statusData.checking = false;
        statusEpoch++;
        renderStatus();
      }
      fetchStatus({ silent: true });
    } catch (err) {
      handleActionError(err, '立即检测');
      var code = err && err.code;
      if (code === 'PAUSED' || code === 'NOT_CONFIGURED' || code === 'CHECK_TIMEOUT') {
        fetchStatus({ silent: true });
      }
    } finally {
      locks.check = false;
      refreshControls();
    }
  }

  async function doPause() {
    if (locks.pauseResume) return;
    locks.pauseResume = true;
    refreshControls();
    try {
      var data = await apiRequest('POST', '/pause', {});
      if (data && data.state) {
        applyStatus(data, { invalidate: true });
        toast('success', '已暂停自动检测',
          (data.pause && data.pause.reason) ? data.pause.reason : '守护进程不再发起检测与登录，直到你恢复。');
      }
      fetchStatus({ silent: true });
    } catch (err) {
      handleActionError(err, '暂停');
    } finally {
      locks.pauseResume = false;
      refreshControls();
    }
  }

  async function doResume() {
    if (locks.pauseResume) return;
    locks.pauseResume = true;
    refreshControls();
    try {
      var data = await apiRequest('POST', '/resume', {});
      if (data && data.state) {
        applyStatus(data, { invalidate: true });
        if (data.state === 'UNCONFIGURED' || !data.configured) {
          toast('success', '已解除暂停', '当前尚未配置，保存配置后才会开始自动检测。');
        } else if (data.last_result) {
          showOutcomeToast(data.last_result, { prefix: '已恢复 · ' });
        } else {
          toast('success', '已恢复自动检测', '下一轮检测即将开始。');
        }
      }
      fetchStatus({ silent: true });
    } catch (err) {
      handleActionError(err, '恢复');
    } finally {
      locks.pauseResume = false;
      refreshControls();
    }
  }

  function onPauseResumeClick() {
    if (!statusData) return;
    var paused = !!(statusData.paused || statusData.state === 'PAUSED');
    if (paused) {
      doResume();
    } else {
      doPause();
    }
  }

  function onReconnectToggle() {
    if (!statusData || !statusData.configured || locks.pauseResume) return;
    var paused = !!(statusData.paused || statusData.state === 'PAUSED');
    if (paused) {
      doResume();
    } else {
      doPause();
    }
  }

  /* ---------- 配置表单与网卡 ---------- */

  function getSelectedMode() {
    var el = document.querySelector('#configForm input[name="network_mode"]:checked');
    return (el && MODES.indexOf(el.value) >= 0) ? el.value : 'wired';
  }

  function ifaceOptionLabel(i) {
    var parts = [];
    if (i.type) {
      parts.push(i.type === 'wired' ? '有线' : (i.type === 'wireless' ? '无线' : '其他'));
    }
    parts.push(i.operstate || 'unknown');
    var ips = (Array.isArray(i.ipv4) && i.ipv4.length) ? i.ipv4.join(', ') : '无 IPv4';
    parts.push(ips);
    if (i.gateway) parts.push('网关 ' + i.gateway);
    else if (i.gateway_ambiguous) parts.push('网关不唯一');
    if (i.ssid) parts.push('SSID ' + i.ssid);
    else if (i.ssid_error) parts.push('SSID 读取失败');
    return i.name + ' — ' + parts.join(' · ');
  }

  function findIface(name) {
    for (var i = 0; i < interfacesData.length; i++) {
      if (interfacesData[i].name === name) return interfacesData[i];
    }
    return null;
  }

  function renderInterfaceOptions(opts) {
    opts = opts || {};
    var preferred = (opts.preferred !== undefined) ? opts.preferred : null;
    var keepMissing = opts.keepMissing !== false;
    var mode = getSelectedMode();
    var wantType = mode === 'wired' ? 'wired' : 'wireless';
    var select = $('interfaceSelect');
    var previous = (preferred !== null) ? preferred : select.value;

    var candidates = interfacesData.filter(function (i) { return i.type === wantType; });
    var entries = candidates.map(function (i) {
      return { name: i.name, label: ifaceOptionLabel(i), disabled: false };
    });

    if (previous && !entries.some(function (e) { return e.name === previous; })) {
      if (keepMissing) {
        var known = findIface(previous);
        entries.push({
          name: previous,
          label: known ? ifaceOptionLabel(known) + '（当前已选）' : previous + '（当前已选，不在候选列表）',
          disabled: false
        });
      } else if (interfacesData.length === 0) {
        entries.push({ name: previous, label: previous + '（网卡列表未加载）', disabled: false });
      }
    }

    if (!entries.length) {
      var cfgIface = configData && configData.interface;
      entries.push({
        name: cfgIface || '',
        label: cfgIface ? cfgIface + '（网卡列表未加载）' : '未发现可用的' + (wantType === 'wired' ? '有线' : '无线') + '网卡',
        disabled: !cfgIface
      });
    }

    select.textContent = '';
    entries.forEach(function (e) {
      var opt = document.createElement('option');
      opt.value = e.name;
      opt.textContent = e.label;
      if (e.disabled) opt.disabled = true;
      select.appendChild(opt);
    });

    var target = previous;
    var targetOk = target && entries.some(function (e) { return e.name === target && !e.disabled; });
    if (!targetOk) {
      var cfgIface2 = configData && configData.interface;
      if (cfgIface2 && entries.some(function (e) { return e.name === cfgIface2 && !e.disabled; })) {
        target = cfgIface2;
      } else {
        var first = null;
        for (var i = 0; i < entries.length; i++) {
          if (!entries[i].disabled && entries[i].name) { first = entries[i]; break; }
        }
        target = first ? first.name : '';
      }
    }
    select.value = target || '';
    updateIfaceHint();
  }

  function updateIfaceHint() {
    var hint = $('ifaceHint');
    var name = $('interfaceSelect').value;
    hint.classList.remove('text-warn', 'text-danger');
    if (!name) {
      hint.textContent = '没有可选的网卡。请检查网络接口，或点击“刷新网卡列表”重试。';
      return;
    }
    var item = findIface(name);
    if (!item) {
      hint.textContent = '当前输入 ' + name + '；网卡详情暂不可用，保存时后端会再次校验网卡、网关与门户特征。';
      return;
    }
    var parts = [];
    parts.push((item.type === 'wired' ? '有线网卡' : (item.type === 'wireless' ? '无线网卡' : '接口')) + ' ' + item.name);
    parts.push('状态 ' + (item.operstate || 'unknown'));
    if (item.mac) parts.push('MAC ' + item.mac);
    var ips = (Array.isArray(item.ipv4) && item.ipv4.length) ? item.ipv4.join(', ') : '无 IPv4';
    parts.push('IPv4 ' + ips);
    if (item.gateway) parts.push('网关 ' + item.gateway);
    else if (item.gateway_ambiguous) parts.push('网关不唯一');
    else parts.push('无默认网关');
    if (item.type === 'wireless') {
      if (item.ssid) parts.push('SSID ' + item.ssid);
      else if (item.ssid_error) parts.push('SSID 读取失败：' + ssidErrorLabel(item.ssid_error));
    }

    var text = parts.join(' · ');
    var mode = getSelectedMode();
    var warn = false;
    if (mode !== 'wired') {
      if (item.type !== 'wireless') {
        text += '。所选网卡不是无线接口，无法匹配 Wi-Fi SSID。';
        warn = true;
      } else if (item.ssid_error) {
        text += '。无法读取当前 SSID，检测时会跳过登录。';
        warn = true;
      } else if (item.ssid && item.ssid !== mode) {
        text += '。当前 SSID 与所选模式 ' + mode + ' 不一致，检测时会跳过登录。';
        warn = true;
      }
    } else if (item.type !== 'wired') {
      text += '。所选网卡不是有线接口，保存时可能被拒绝。';
      warn = true;
    }
    hint.textContent = text;
    hint.classList.toggle('text-warn', warn);
    hint.classList.toggle('text-danger', item.operstate === 'down');
  }

  function updatePasswordUi(saved) {
    var input = $('passwordInput');
    if (saved) {
      input.placeholder = '已保存，留空沿用';
      $('passwordHint').textContent = '密码已加密保存。留空表示沿用原密码；输入新密码将更新凭据。';
    } else {
      input.placeholder = '请输入密码';
      $('passwordHint').textContent = '尚未保存密码，首次配置必须填写。密码不会回显到页面，也不会写入日志。';
    }
  }

  function resetPasswordVisibility() {
    var input = $('passwordInput');
    var btn = $('togglePasswordBtn');
    input.type = 'password';
    btn.textContent = '显示';
    btn.setAttribute('aria-pressed', 'false');
    btn.setAttribute('aria-label', '显示密码');
  }

  function togglePasswordVisibility() {
    var input = $('passwordInput');
    var btn = $('togglePasswordBtn');
    var show = input.type === 'password';
    input.type = show ? 'text' : 'password';
    btn.textContent = show ? '隐藏' : '显示';
    btn.setAttribute('aria-pressed', show ? 'true' : 'false');
    btn.setAttribute('aria-label', show ? '隐藏密码' : '显示密码');
    input.focus();
  }

  function fillConfigForm(config) {
    if (!config) return;
    var mode = MODES.indexOf(config.network_mode) >= 0 ? config.network_mode : 'wired';
    var radios = document.querySelectorAll('#configForm input[name="network_mode"]');
    for (var i = 0; i < radios.length; i++) {
      radios[i].checked = radios[i].value === mode;
    }

    $('usernameInput').value = config.username || '';
    $('intervalInput').value = (config.interval_seconds !== null && config.interval_seconds !== undefined)
      ? config.interval_seconds
      : 30;
    $('passwordInput').value = '';
    resetPasswordVisibility();

    var pill = $('configStatePill');
    pill.textContent = config.configured ? '已配置' : '未配置';
    pill.classList.toggle('pill-ok', !!config.configured);
    pill.classList.toggle('pill-idle', !config.configured);

    updatePasswordUi(!!config.password_saved);

    if (interfacesLoaded) {
      renderInterfaceOptions({ preferred: config.interface || '' });
    }
    refreshControls();
  }

  async function fetchConfig(opts) {
    var silent = !!(opts && opts.silent);
    try {
      var data = await apiRequest('GET', '/config');
      configData = data;
      configLoaded = true;
      fillConfigForm(data);
    } catch (err) {
      configLoaded = true;
      if (!silent) toast('error', '加载配置失败', err.message);
    } finally {
      refreshControls();
    }
  }

  async function fetchInterfaces(opts) {
    var silent = !!(opts && opts.silent);
    locks.interfaces = true;
    refreshControls();
    try {
      var data = await apiRequest('GET', '/interfaces');
      interfacesData = (data && Array.isArray(data.interfaces)) ? data.interfaces : [];
      interfacesLoaded = true;
      renderInterfaceOptions({});
    } catch (err) {
      if (!interfacesLoaded) interfacesData = [];
      if (!silent) toast('error', '加载网卡列表失败', err.message);
      updateIfaceHint();
    } finally {
      locks.interfaces = false;
      refreshControls();
    }
  }

  function showFormError(message, fieldId) {
    var box = $('formError');
    box.textContent = message;
    box.hidden = false;
    if (fieldId) {
      var el = $(fieldId);
      if (el) {
        el.setAttribute('aria-invalid', 'true');
        try { el.focus({ preventScroll: true }); } catch (e) { el.focus(); }
        if (typeof el.scrollIntoView === 'function') {
          el.scrollIntoView({ block: 'center', behavior: 'smooth' });
        }
      }
    }
  }

  function clearFormError() {
    var box = $('formError');
    if (!box.hidden) {
      box.hidden = true;
      box.textContent = '';
    }
    var form = $('configForm');
    var invalid = form.querySelectorAll('[aria-invalid="true"]');
    for (var i = 0; i < invalid.length; i++) {
      invalid[i].removeAttribute('aria-invalid');
    }
  }

  function buildConfigPayload(saveAndLogin) {
    var payload = {
      network_mode: getSelectedMode(),
      interface: $('interfaceSelect').value,
      username: $('usernameInput').value.trim(),
      save_and_login: !!saveAndLogin
    };
    var pwd = $('passwordInput').value;
    if (pwd !== '') payload.password = pwd;

    var rawInterval = $('intervalInput').value.trim();
    if (rawInterval !== '') {
      var n = Number(rawInterval);
      if (Number.isInteger(n)) payload.interval_seconds = n;
    }
    return payload;
  }

  function validateConfigPayload(payload) {
    if (!payload.interface) {
      return { fieldId: 'interfaceSelect', message: '请选择网卡后再保存。' };
    }
    var iface = findIface(payload.interface);
    if (iface) {
      var wantType = payload.network_mode === 'wired' ? 'wired' : 'wireless';
      if (iface.type !== wantType) {
        return { fieldId: 'interfaceSelect', message: '所选网卡类型与网络模式不匹配，请重新选择网卡。' };
      }
    }
    if (!payload.username) {
      return { fieldId: 'usernameInput', message: '请输入账号（学号）。' };
    }
    var pwd = $('passwordInput').value;
    var saved = !!(configData && configData.password_saved);
    var prevUser = configData ? (configData.username || '') : '';
    if (!pwd) {
      if (!saved) {
        return { fieldId: 'passwordInput', message: '尚未保存密码，请输入密码后再保存。' };
      }
      if (prevUser && payload.username !== prevUser) {
        return { fieldId: 'passwordInput', message: '用户名已修改，请重新输入密码以确认身份（不会沿用旧密码）。' };
      }
    }
    var rawInterval = $('intervalInput').value.trim();
    if (rawInterval !== '') {
      var n = Number(rawInterval);
      if (!Number.isInteger(n) || n < 10 || n > 300) {
        return { fieldId: 'intervalInput', message: '检测间隔需为 10–300 之间的整数。' };
      }
    }
    return null;
  }

  function formErrorField(err) {
    var code = err && err.code;
    var details = (err && err.details) || {};
    if (code === 'PASSWORD_REQUIRED' || code === 'PASSWORD_REQUIRED_FOR_NEW_USERNAME' || code === 'CREDENTIAL_CORRUPT') {
      return 'passwordInput';
    }
    if (code === 'GATEWAY_UNAVAILABLE' || code === 'PORTAL_SIGNATURE_MISMATCH' || code === 'INTERFACE_INVALID' || code === 'SSID_UNAVAILABLE') {
      return 'interfaceSelect';
    }
    if (code === 'VALIDATION_ERROR' && details.field === 'interval_seconds') {
      return 'intervalInput';
    }
    if (code === 'VALIDATION_ERROR' && details.field === 'username') {
      return 'usernameInput';
    }
    if (code === 'VALIDATION_ERROR' && details.field === 'interface') {
      return 'interfaceSelect';
    }
    return '';
  }

  async function saveConfig(saveAndLogin) {
    if (locks.save) return;
    var payload = buildConfigPayload(saveAndLogin);
    var problem = validateConfigPayload(payload);
    if (problem) {
      showFormError(problem.message, problem.fieldId);
      toast('warn', '请检查表单内容', problem.message);
      return;
    }

    clearFormError();
    locks.save = true;
    refreshControls();

    try {
      var res = await apiRequest('PUT', '/config', payload);
      if (res && res.config) {
        configData = res.config;
        configLoaded = true;
        fillConfigForm(res.config);
      }
      if (res && res.status) {
        applyStatus(res.status, { invalidate: true });
      }
      if (res && res.restart_required) {
        toast('info', '需要重启守护进程', '监听地址已修改，将在下次启动后生效。');
      }

      if (saveAndLogin) {
        if (res && res.login) {
          showOutcomeToast(res.login, { prefix: '保存成功 · ' });
          if (res.status && res.status.paused && res.status.pause && res.status.pause.kind &&
              res.status.pause.kind !== 'manual' && res.login.outcome === 'failure') {
            toast('warn', '已自动暂停', res.status.pause.reason || '登录失败已触发自动暂停，请处理后再恢复。');
          }
        } else if (res && res.status && res.status.paused) {
          toast('success', '配置已保存', '当前处于暂停状态，未执行登录；如需立即检测请先恢复自动检测。');
        } else {
          toast('success', '配置已保存', '未执行登录，等待下一轮自动检测。');
        }
      } else {
        toast('success', '配置已保存', res && res.restart_required
          ? '网卡与网关绑定已更新；监听地址修改将在重启后生效。'
          : '网卡与网关绑定已更新。');
      }

      fetchStatus({ silent: true });
      fetchInterfaces({ silent: true });
    } catch (err) {
      clearFormError();
      var field = formErrorField(err);
      var msg = (err && err.message) ? err.message : '保存失败';
      var code = err && err.code;
      showFormError(msg + (code ? '（' + code + '）' : ''), field);
      toast('error', saveAndLogin ? '保存并登录失败' : '保存配置失败',
        msg + (code && msg.indexOf(code) === -1 ? '（' + code + '）' : ''));
      if (code === 'CSRF_FAILED' || code === 'CREDENTIAL_CORRUPT') {
        fetchStatus({ silent: true });
      }
    } finally {
      locks.save = false;
      refreshControls();
    }
  }

  /* ---------- 清除配置与日志 ---------- */

  function openClearDialog() {
    var dialog = $('confirmDialog');
    if (dialog && typeof dialog.showModal === 'function') {
      if (!dialog.open) dialog.showModal();
    } else if (window.confirm('确定清除凭据与日志吗？此操作不可撤销。')) {
      doClear();
    }
  }

  async function doClear() {
    if (locks.clear) return;
    locks.clear = true;
    refreshControls();
    try {
      var res = await apiRequest('DELETE', '/config', {});
      logsEpoch++;
      logsData = { lines: [], count: 0, limit: logsLimit, has_more: false, total_bytes: 0 };
      logsLoaded = true;
      renderLogs();

      if (res && res.status) {
        applyStatus(res.status, { invalidate: true });
      }
      toast('success', '已清除凭据与日志', '账号与密码已删除，日志已清空，状态回到未配置。');

      await Promise.allSettled([
        fetchConfig({ silent: true }),
        fetchInterfaces({ silent: true }),
        fetchLogs({ silent: true }),
        fetchStatus({ silent: true })
      ]);
    } catch (err) {
      handleActionError(err, '清除');
    } finally {
      locks.clear = false;
      refreshControls();
    }
  }

  /* ---------- 日志 ---------- */

  function buildLogLine(line) {
    var row = document.createElement('div');
    row.className = 'log-line';
    var m = /^(\S+)\s+(TRACE|DEBUG|INFO|WARN|ERROR|FATAL)\s+([\s\S]*)$/.exec(line);
    if (m) {
      row.classList.add('level-' + m[2].toLowerCase());
      var t = document.createElement('span');
      t.className = 'log-time';
      t.textContent = m[1];
      var lv = document.createElement('span');
      lv.className = 'log-level';
      lv.textContent = m[2];
      var body = document.createElement('span');
      body.className = 'log-body';
      body.textContent = m[3];
      row.appendChild(t);
      row.appendChild(lv);
      row.appendChild(body);
    } else {
      var plain = document.createElement('span');
      plain.className = 'log-body';
      plain.textContent = line;
      row.appendChild(plain);
    }
    return row;
  }

  function renderLogsEmpty(title, sub) {
    var view = $('logView');
    view.textContent = '';
    var empty = document.createElement('div');
    empty.className = 'log-empty';
    var strong = document.createElement('strong');
    strong.textContent = title;
    var span = document.createElement('span');
    span.textContent = sub;
    empty.appendChild(strong);
    empty.appendChild(span);
    view.appendChild(empty);
  }

  function renderLogsError(err) {
    var msg = (err && err.message) ? err.message : '请稍后点击“刷新日志”重试。';
    renderLogsEmpty('日志加载失败', msg);
    $('logsMeta').textContent = '无法读取日志';
    $('logFootNote').textContent = '';
    refreshControls();
  }

  function renderLogs() {
    var data = logsData;
    if (!data) return;
    var view = $('logView');
    var lines = Array.isArray(data.lines) ? data.lines : [];
    var count = (typeof data.count === 'number') ? data.count : lines.length;
    var limit = (data.limit !== null && data.limit !== undefined) ? data.limit : logsLimit;
    logsLimit = limit;

    $('logsMeta').textContent = count + ' 行 · 日志占用 ' + fmtBytes(data.total_bytes) + '（达到 128 KiB 自动轮转）' +
      (data.has_more ? ' · 还有更早日志' : '');
    $('logFootNote').textContent = data.has_more
      ? '已显示最近 ' + count + ' 行，可加载更早日志。'
      : (count > 0 ? '已显示全部 ' + count + ' 行（按时间升序，最新在底部）。' : '');

    var prevScroll = view.scrollTop;
    if (!lines.length) {
      renderLogsEmpty('暂无日志', '守护进程产生新的运行事件后会显示在这里。');
    } else {
      view.textContent = '';
      var frag = document.createDocumentFragment();
      for (var i = 0; i < lines.length; i++) {
        frag.appendChild(buildLogLine(String(lines[i])));
      }
      view.appendChild(frag);
    }

    if ($('autoScrollToggle').checked) {
      view.scrollTop = view.scrollHeight;
    } else {
      view.scrollTop = prevScroll;
    }
    refreshControls();
  }

  async function fetchLogs(opts) {
    var silent = !!(opts && opts.silent);
    var epoch = logsEpoch;
    var mySeq = ++logsReqSeq;
    var limit = logsLimit;

    if (!silent) {
      logsManualPending++;
      locks.logs = true;
      refreshControls();
    }
    try {
      var data = await apiRequest('GET', '/logs?limit=' + encodeURIComponent(limit));
      if (epoch !== logsEpoch || mySeq !== logsReqSeq) return;
      logsData = data;
      logsLoaded = true;
      renderLogs();
    } catch (err) {
      if (epoch !== logsEpoch || mySeq !== logsReqSeq) return;
      if (!silent) toast('error', '加载日志失败', err && err.message ? err.message : '请求失败');
      if (!logsLoaded) renderLogsError(err);
    } finally {
      if (!silent) {
        logsManualPending = Math.max(0, logsManualPending - 1);
        if (logsManualPending === 0) {
          locks.logs = false;
        }
        refreshControls();
      }
    }
  }

  async function loadMoreLogs() {
    if (locks.logs) return;
    var next = Math.min(MAX_LOG_LIMIT, Math.max(logsLimit + 200, logsLimit * 2));
    logsLimit = next;
    var sel = $('logLimitSelect');
    var found = false;
    for (var i = 0; i < sel.options.length; i++) {
      if (Number(sel.options[i].value) === next) { found = true; break; }
    }
    if (!found) {
      var opt = document.createElement('option');
      opt.value = String(next);
      opt.textContent = String(next);
      sel.appendChild(opt);
    }
    sel.value = String(next);
    await fetchLogs({});
  }

  /* ---------- 事件绑定与启动 ---------- */

  function bindEvents() {
    var form = $('configForm');

    form.addEventListener('submit', function (e) {
      e.preventDefault();
      saveConfig(true);
    });
    form.addEventListener('input', clearFormError);
    form.addEventListener('change', clearFormError);

    $('saveBtn').addEventListener('click', function () { saveConfig(false); });
    $('checkBtn').addEventListener('click', doCheck);
    $('pauseResumeBtn').addEventListener('click', onPauseResumeClick);
    $('autoReconnectToggle').addEventListener('click', onReconnectToggle);

    $('refreshStatusBtn').addEventListener('click', function () { fetchStatus({}); });
    $('refreshIfacesBtn').addEventListener('click', function () { fetchInterfaces({}); });
    $('refreshLogsBtn').addEventListener('click', function () { fetchLogs({}); });

    $('interfaceSelect').addEventListener('change', function () {
      updateIfaceHint();
    });

    var radios = form.querySelectorAll('input[name="network_mode"]');
    for (var i = 0; i < radios.length; i++) {
      radios[i].addEventListener('change', function () {
        renderInterfaceOptions({ preferred: null, keepMissing: false });
        updateIfaceHint();
      });
    }

    $('togglePasswordBtn').addEventListener('click', togglePasswordVisibility);

    $('clearBtn').addEventListener('click', openClearDialog);

    var dialog = $('confirmDialog');
    $('confirmCancelBtn').addEventListener('click', function () {
      if (dialog && dialog.open) dialog.close('cancel');
    });
    $('confirmOkBtn').addEventListener('click', function () {
      if (dialog && dialog.open) dialog.close('ok');
      doClear();
    });
    if (dialog) {
      dialog.addEventListener('click', function (e) {
        if (e.target === dialog) dialog.close('cancel');
      });
    }

    $('autoScrollToggle').addEventListener('change', function () {
      if (this.checked) {
        var view = $('logView');
        view.scrollTop = view.scrollHeight;
      }
    });
    $('logAutoRefreshToggle').addEventListener('change', function () {
      if (this.checked) fetchLogs({});
    });
    $('logLimitSelect').addEventListener('change', function () {
      var n = parseInt(this.value, 10);
      logsLimit = (Number.isInteger(n) && n >= 1) ? Math.min(MAX_LOG_LIMIT, n) : 200;
      fetchLogs({});
    });
    $('loadMoreLogsBtn').addEventListener('click', loadMoreLogs);

    document.addEventListener('visibilitychange', function () {
      if (document.hidden) {
        $('liveIndicator').classList.add('is-stale');
      } else {
        fetchStatus({ silent: true });
        fetchLogs({ silent: true });
      }
    });
  }

  function init() {
    bindEvents();
    refreshControls();
    updateStatusUpdatedText();

    Promise.allSettled([
      fetchStatus({}),
      fetchConfig({}),
      fetchInterfaces({}),
      fetchLogs({})
    ]);

    setInterval(function () {
      if (document.hidden) return;
      fetchStatus({ silent: true, fromPoll: true });
    }, STATUS_POLL_MS);

    setInterval(function () {
      if (document.hidden) return;
      if (!$('logAutoRefreshToggle').checked) return;
      fetchLogs({ silent: true });
    }, LOG_POLL_MS);

    setInterval(tickCountdown, 500);
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
