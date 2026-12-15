(() => {
  const state = {
    data: null,
    activeTab: 'kontrol',
    activeLog: 'gnirehtet',
    selectedPreset: 'adem',
    currentRemoteDir: '/sdcard/Download',
    remoteEntries: [],
    filesLoadedForSerial: '',
    confirmResolver: null,
  };

  const $ = (sel) => document.querySelector(sel);
  const $$ = (sel) => Array.from(document.querySelectorAll(sel));

  function esc(str) {
    return String(str ?? '').replace(/[&<>"']/g, (ch) => ({
      '&': '&amp;',
      '<': '&lt;',
      '>': '&gt;',
      '"': '&quot;',
      "'": '&#39;',
    }[ch]));
  }

  function formatBytes(bytes) {
    const n = Number(bytes || 0);
    if (n <= 0) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    const i = Math.min(units.length - 1, Math.floor(Math.log(n) / Math.log(1024)));
    const val = n / Math.pow(1024, i);
    return `${val >= 10 || i === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[i]}`;
  }

  function toast(msg, type = 'ok') {
    const host = $('#toastHost');
    const el = document.createElement('div');
    el.className = `toast ${type}`;
    el.textContent = msg;
    host.appendChild(el);
    setTimeout(() => {
      el.remove();
    }, 3400);
  }

  function confirmDialog(title, message, okLabel = 'Hapus') {
    return new Promise((resolve) => {
      state.confirmResolver = resolve;
      $('#confirmTitle').textContent = title;
      $('#confirmMessage').textContent = message;
      $('#confirmOkBtn').textContent = okLabel;
      $('#confirmModal').classList.remove('hidden');
    });
  }

  function closeConfirm(result) {
    $('#confirmModal').classList.add('hidden');
    if (state.confirmResolver) {
      const fn = state.confirmResolver;
      state.confirmResolver = null;
      fn(result);
    }
  }

  async function api(url, opts = {}) {
    const res = await fetch(url, opts);
    let body = {};
    try {
      body = await res.json();
    } catch (_) {
      body = {};
    }
    if (!res.ok) {
      throw new Error(body.error || `Request gagal (${res.status})`);
    }
    return body;
  }

  function postJSON(url, payload = {}) {
    return api(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  }

  function applyTheme(theme) {
    const next = theme === 'light' ? 'light' : 'dark';
    document.documentElement.setAttribute('data-theme', next);
    $('#themeIconSun').classList.toggle('hidden', next !== 'dark');
    $('#themeIconMoon').classList.toggle('hidden', next === 'dark');
    if ($('#cfgTheme')) $('#cfgTheme').value = next;
  }

  function switchTab(tab) {
    state.activeTab = tab;
    $$('.nav-btn').forEach((btn) => btn.classList.toggle('active', btn.dataset.tab === tab));
    $$('.tab-panel').forEach((p) => p.classList.toggle('active', p.id === `tab-${tab}`));
    if (tab === 'transfer' && state.data?.selectedSerial && state.filesLoadedForSerial !== state.data.selectedSerial) {
      loadFiles(state.currentRemoteDir);
    }
    if (tab === 'log') {
      refreshLogs();
    }
  }

  function readCustomPresetFromUI() {
    return {
      screenOff: $('#custScreenOff').checked,
      stayAwake: $('#custStayAwake').checked,
      noAudio: $('#custNoAudio').checked,
      fullscreen: $('#custFullscreen').checked,
      keepVdContent: $('#custKeepVdContent').checked,
      gamepadUhid: $('#custGamepadUhid').checked,
      newDisplay: $('#custNewDisplay').value || '',
      audioSource: $('#custAudioSource').value || '',
      videoCodec: $('#custVideoCodec').value || '',
      startApp: $('#custStartApp').value || '',
      maxFps: Number($('#custMaxFps').value) || 30,
      maxSize: Number($('#custMaxSize').value) || 0,
      bitrateMbps: Number($('#custBitrate').value) || 4,
    };
  }

  function populateCustomPresetUI(c) {
    if (!c) return;
    if (document.activeElement?.closest('#customPresetDetails')) return;
    $('#custScreenOff').checked = !!c.screenOff;
    $('#custStayAwake').checked = !!c.stayAwake;
    $('#custNoAudio').checked = !!c.noAudio;
    $('#custFullscreen').checked = !!c.fullscreen;
    $('#custKeepVdContent').checked = c.keepVdContent !== false;
    $('#custGamepadUhid').checked = !!c.gamepadUhid;
    $('#custNewDisplay').value = c.newDisplay || '';
    $('#custAudioSource').value = c.audioSource || '';
    $('#custVideoCodec').value = c.videoCodec || '';
    if (c.startApp && $('#custStartApp').querySelector(`option[value="${CSS.escape(c.startApp)}"]`)) {
      $('#custStartApp').value = c.startApp;
    }
    $('#custMaxFps').value = String(c.maxFps || 30);
    $('#custMaxSize').value = String(c.maxSize ?? 1280);
    $('#custBitrate').value = String(c.bitrateMbps || 4);
  }

  function renderState(d) {
    state.data = d;
    applyTheme(d.config?.theme || 'dark');

    const activePreset = d.process?.scrcpyRunning ? (d.process.scrcpyPreset || d.config?.activePreset) : (state.selectedPreset || d.config?.activePreset || 'adem');
    state.selectedPreset = activePreset;
    if (d.display?.newDisplaySpec && $('#desktopPresetMeta')) {
      $('#desktopPresetMeta').textContent = `${d.display.newDisplaySpec} · ${d.display.scalePct}% Scale · Fullscreen (-f)`;
    }
    $$('.preset-card').forEach((c) => c.classList.toggle('active', c.dataset.preset === activePreset));
    populateCustomPresetUI(d.config?.customPreset);

    // Tools status alert + badges
    const tools = d.tools || {};
    const missingMain = !tools.hasAdb || !tools.hasScrcpy;
    $('#toolsAlert').classList.toggle('hidden', !missingMain);
    if (missingMain) {
      const miss = [];
      if (!tools.hasAdb) miss.push('adb.exe');
      if (!tools.hasScrcpy) miss.push('scrcpy.exe');
      $('#toolsAlertText').textContent = `Missing: ${miss.join(', ')}. Drop RelayDeck.exe into your scrcpy folder or use Auto Download.`;
    }
    $('#gnirehtetHint').textContent = tools.hasGnirehtet
      ? 'Run "Install gnirehtet.apk" once if Android 14+ blocks the older target SDK.'
      : 'gnirehtet.exe not found yet. Extract gnirehtet-rust into your tools folder or click Auto Download.';

    if (document.activeElement !== $('#cfgToolsDir')) {
      $('#cfgToolsDir').value = d.config?.toolsDir || tools.dir || '';
    }
    if (document.activeElement !== $('#cfgPullDir')) {
      $('#cfgPullDir').value = d.config?.pullDir || '';
    }
    $('#cfgAutoStop').checked = d.config?.autoStopGnirehtet !== false;

    $('#toolBadges').innerHTML = [
      ['adb', tools.hasAdb],
      ['scrcpy', tools.hasScrcpy],
      ['gnirehtet', tools.hasGnirehtet],
      ['gnirehtet.apk', tools.hasGnirehtetApk],
    ].map(([name, ok]) => `<span class="pill ${ok ? 'ok' : 'warn'}">${esc(name)}: ${ok ? 'Ready' : 'Missing'}</span>`).join('');

    // Devices & sidebar status
    const devs = d.devices || [];
    const selDev = devs.find((x) => x.serial === d.selectedSerial) || devs[0];
    const dot = $('#sidebarDot');
    dot.classList.remove('ok', 'warn');

    if (!selDev) {
      $('#sidebarDeviceLabel').textContent = 'Waiting for phone...';
      $('#unauthAlert').classList.add('hidden');
      $('#setupGuideCard')?.classList.toggle('hidden', !tools.hasAdb);
    } else if (selDev.state === 'unauthorized') {
      dot.classList.add('warn');
      $('#sidebarDeviceLabel').textContent = `${selDev.serial} (Allow USB)`;
      $('#unauthAlert').classList.remove('hidden');
      $('#setupGuideCard')?.classList.add('hidden');
    } else if (selDev.state === 'device') {
      dot.classList.add('ok');
      $('#sidebarDeviceLabel').textContent = d.telemetry?.marketName || selDev.model || selDev.serial;
      $('#unauthAlert').classList.add('hidden');
      $('#setupGuideCard')?.classList.add('hidden');
    } else {
      dot.classList.add('warn');
      $('#sidebarDeviceLabel').textContent = `${selDev.serial} (${selDev.state})`;
      $('#unauthAlert').classList.add('hidden');
      $('#setupGuideCard')?.classList.add('hidden');
    }

    const devSelect = $('#deviceSelect');
    if (devs.length > 1) {
      devSelect.classList.remove('hidden');
      devSelect.innerHTML = devs.map((x) => `<option value="${esc(x.serial)}" ${x.serial === d.selectedSerial ? 'selected' : ''}>${esc(x.model || x.serial)} (${esc(x.state)})</option>`).join('');
    } else {
      devSelect.classList.add('hidden');
    }

    // Telemetry strip
    const tel = d.telemetry;
    if (tel) {
      $('#telModel').textContent = tel.marketName || tel.serial;
      $('#telAndroid').textContent = tel.androidVersion ? `Android ${tel.androidVersion} · ${tel.serial}` : tel.serial;
      $('#telLevel').textContent = `${tel.level}%`;
      const chMap = {
        charging: ['Charging', 'ok'],
        paused: ['Paused (Protected)', 'ok'],
        full: ['Full', 'ok'],
        discharging: ['On Battery', ''],
      };
      const [chLabel, chCls] = chMap[tel.chargingState] || [tel.chargingState || '-', ''];
      const chPill = $('#telCharging');
      chPill.textContent = chLabel;
      chPill.className = `pill ${chCls}`;

      const plugMap = { usb: 'USB Cable', ac: 'AC Charger', wireless: 'Wireless', none: 'Battery' };
      $('#telPlugged').textContent = plugMap[tel.plugged] || tel.plugged;

      $('#telTemp').textContent = `${Number(tel.tempC).toFixed(1)}°C`;
      const tempBadge = $('#telTempBadge');
      const tLabel = tel.tempStatus === 'panas' ? 'Hot' : (tel.tempStatus === 'hangat' ? 'Warm' : 'Cool');
      const tCls = tel.tempStatus === 'panas' ? 'danger' : (tel.tempStatus === 'hangat' ? 'warn' : 'ok');
      tempBadge.textContent = tLabel;
      tempBadge.className = `pill ${tCls}`;
      $('#telUpdated').textContent = `Updated ${tel.updatedAt}`;

      $('#telStorageText').textContent = `${formatBytes(tel.storageUsed)} / ${formatBytes(tel.storageTotal)}`;
      $('#telStorageBar').style.width = `${Math.min(100, Math.max(0, tel.storageUsedPct || 0))}%`;
      $('#telStoragePct').textContent = tel.storageAvail ? `${formatBytes(tel.storageAvail)} free (${tel.storageUsedPct}%)` : '-';

      $('#miniTemp').textContent = `${Number(tel.tempC).toFixed(1)}°C`;
      $('#miniBatt').textContent = `${tel.level}%`;
    } else {
      $('#telModel').textContent = selDev ? (selDev.model || selDev.serial) : 'Not connected';
      $('#telAndroid').textContent = d.lastPollErr
        ? `ADB error: ${d.lastPollErr}`
        : (selDev ? `Status: ${selDev.state}` : 'Plug in via USB with USB Debugging enabled');
      $('#telLevel').textContent = '--%';
      $('#telCharging').textContent = '-';
      $('#telCharging').className = 'pill';
      $('#telPlugged').textContent = '-';
      $('#telTemp').textContent = '--.-°C';
      $('#telTempBadge').textContent = '-';
      $('#telTempBadge').className = 'pill';
      $('#telUpdated').textContent = '-';
      $('#telStorageText').textContent = '- / -';
      $('#telStorageBar').style.width = '0%';
      $('#telStoragePct').textContent = '-';
      $('#miniTemp').textContent = '--.-°C';
      $('#miniBatt').textContent = '--%';
    }

    // Running states
    const scRunning = !!d.process?.scrcpyRunning;
    const scTag = $('#scrcpyStateTag');
    scTag.textContent = scRunning ? `Active · ${d.process.scrcpyPreset}` : 'Off';
    scTag.classList.toggle('running', scRunning);
    $('#startScrcpyBtn').textContent = scRunning ? 'Restart Mirror' : 'Start Mirror';
    $('#stopScrcpyBtn').classList.toggle('hidden', !scRunning);

    const gnRunning = !!d.process?.gnirehtetRunning;
    const gnTag = $('#gnirehtetStateTag');
    gnTag.textContent = gnRunning ? 'Active' : 'Off';
    gnTag.classList.toggle('running', gnRunning);
    $('#startGnirehtetBtn').classList.toggle('hidden', gnRunning);
    $('#stopGnirehtetBtn').classList.toggle('hidden', !gnRunning);

    const recRunning = !!d.process?.recordingRunning;
    const recBtn = $('#recordToggleBtn');
    if (recBtn) {
      recBtn.textContent = recRunning ? 'Stop Recording' : 'Record MP4';
      recBtn.classList.toggle('btn-danger', recRunning);
      recBtn.classList.toggle('btn-subtle', !recRunning);
    }

    renderNotes(d.config?.quickNotes || []);
  }

  function renderNotes(notes) {
    const host = $('#notesList');
    if (!notes.length) {
      host.innerHTML = '<div class="empty-cell">No saved notes yet.</div>';
      return;
    }
    host.innerHTML = notes.map((n) => `
      <div class="note-item" data-id="${esc(n.id)}">
        <div class="note-main">
          <div class="note-text ${n.kind === 'url' ? 'mono' : ''}">${esc(n.text)}</div>
          <div class="note-meta">${n.kind === 'url' ? 'Link' : 'Text'} · ${esc(n.createdAt)}</div>
        </div>
        <div class="note-actions">
          <button class="btn btn-subtle btn-sm note-copy">Copy</button>
          ${n.kind === 'url' ? '<button class="btn btn-primary btn-sm note-open">Open</button>' : '<button class="btn btn-primary btn-sm note-type">Type</button>'}
          <button class="btn btn-danger btn-sm note-del">Delete</button>
        </div>
      </div>
    `).join('');
  }

  function renderFiles() {
    const tbody = $('#fileTableBody');
    const q = ($('#fileSearchInput').value || '').trim().toLowerCase();
    const list = state.remoteEntries.filter((e) => !q || e.name.toLowerCase().includes(q));
    if (!list.length) {
      tbody.innerHTML = '<tr><td colspan="4" class="empty-cell">Folder is empty or no matching files.</td></tr>';
      return;
    }
    tbody.innerHTML = list.map((e) => `
      <tr data-path="${esc(e.path)}" data-dir="${e.isDir ? '1' : '0'}" data-name="${esc(e.name)}">
        <td>
          <button class="file-name-btn ${e.isDir ? 'dir' : ''}">${e.isDir ? '[Folder] ' : ''}${esc(e.name)}</button>
        </td>
        <td class="mono">${e.isDir ? '-' : formatBytes(e.size)}</td>
        <td class="mono">${esc(e.modTime)}</td>
        <td class="col-actions">
          ${e.isDir ? '<button class="btn btn-subtle btn-sm row-open">Open</button>' : '<button class="btn btn-primary btn-sm row-pull">Pull</button>'}
          <button class="btn btn-danger btn-sm row-del">Delete</button>
        </td>
      </tr>
    `).join('');
  }

  async function loadFiles(dirPath) {
    try {
      const serial = state.data?.selectedSerial || '';
      const res = await api(`/api/files?path=${encodeURIComponent(dirPath)}&serial=${encodeURIComponent(serial)}`);
      state.currentRemoteDir = res.path;
      state.remoteEntries = res.entries || [];
      state.filesLoadedForSerial = serial;
      $('#currentRemotePath').textContent = res.path;
      $$('.chip').forEach((c) => c.classList.toggle('active', c.dataset.path === res.path));
      renderFiles();
    } catch (err) {
      $('#fileTableBody').innerHTML = `<tr><td colspan="4" class="empty-cell">${esc(err.message)}</td></tr>`;
    }
  }

  async function uploadToPhone(fileList, endpoint, statusEl) {
    if (!fileList || !fileList.length) return;
    const form = new FormData();
    for (const f of fileList) {
      form.append('files', f, f.name);
    }
    statusEl.textContent = `Sending ${fileList.length} file(s) to phone...`;
    try {
      const serial = state.data?.selectedSerial || '';
      const dir = $('#pushTargetDir').value;
      const url = `${endpoint}?serial=${encodeURIComponent(serial)}&dir=${encodeURIComponent(dir)}`;
      const res = await api(url, { method: 'POST', body: form });
      const msg = res.results ? res.results.join('; ') : `Sent ${(res.paths || []).length} file(s) to ${dir}`;
      statusEl.textContent = msg;
      toast(msg, 'ok');
      if (endpoint.includes('/push') && state.activeTab === 'transfer') {
        loadFiles(state.currentRemoteDir);
      }
    } catch (err) {
      statusEl.textContent = err.message;
      toast(err.message, 'err');
    }
  }

  async function refreshState() {
    try {
      const d = await api('/api/state');
      renderState(d);
    } catch (_) {
      // Ignore transient poll errors during shutdown.
    }
  }

  async function refreshLogs() {
    try {
      const logs = await api('/api/logs');
      const items = logs[state.activeLog] || [];
      const view = $('#logViewport');
      if (!items.length) {
        view.textContent = 'No logs yet.';
        return;
      }
      view.textContent = items.map((x) => `[${x.time}] ${x.line}`).join('\n');
      if ($('#logAutoScroll').checked) {
        view.scrollTop = view.scrollHeight;
      }
    } catch (_) {}
  }

  async function startScrcpy(preset) {
    try {
      const payload = { preset };
      if (preset === 'custom') {
        payload.custom = readCustomPresetFromUI();
      }
      await postJSON('/api/scrcpy/start', payload);
      toast(`Mirror started (${preset})`, 'ok');
      await refreshState();
    } catch (err) {
      toast(err.message, 'err');
    }
  }

  function wireEvents() {
    const titlebar = $('#windowTitlebar');
    if (titlebar) {
      titlebar.addEventListener('mousedown', (e) => {
        if (e.button !== 0 || e.target.closest('[data-no-drag]')) return;
        if (e.detail === 2) {
          postJSON('/api/window/maximize').catch(() => {});
          return;
        }
        postJSON('/api/window/drag').catch(() => {});
      });
    }
    $('#winMinBtn')?.addEventListener('click', () => postJSON('/api/window/minimize').catch(() => {}));
    $('#winMaxBtn')?.addEventListener('click', () => postJSON('/api/window/maximize').catch(() => {}));
    $('#winCloseBtn')?.addEventListener('click', () => postJSON('/api/window/close').catch(() => {}));

    $$('.nav-btn').forEach((btn) => btn.addEventListener('click', () => switchTab(btn.dataset.tab)));
    $('#goSettingsBtn').addEventListener('click', () => switchTab('log'));

    $('#themeToggleBtn').addEventListener('click', async () => {
      const cur = document.documentElement.getAttribute('data-theme') || 'dark';
      const next = cur === 'dark' ? 'light' : 'dark';
      applyTheme(next);
      try {
        await postJSON('/api/settings', { theme: next });
      } catch (_) {}
    });

    $('#deviceSelect').addEventListener('change', async (e) => {
      try {
        await postJSON('/api/device/select', { serial: e.target.value });
        state.filesLoadedForSerial = '';
        await refreshState();
      } catch (err) {
        toast(err.message, 'err');
      }
    });

    // Presets: if scrcpy is running, switch immediately (restarting only scrcpy).
    $$('.preset-card').forEach((card) => {
      card.addEventListener('click', async () => {
        const preset = card.dataset.preset;
        state.selectedPreset = preset;
        $$('.preset-card').forEach((c) => c.classList.toggle('active', c.dataset.preset === preset));
        if (state.data?.process?.scrcpyRunning) {
          await startScrcpy(preset);
        }
      });
    });

    $('#applyCustomBtn').addEventListener('click', () => startScrcpy('custom'));
    $('#startScrcpyBtn').addEventListener('click', () => startScrcpy(state.selectedPreset || 'adem'));
    $('#stopScrcpyBtn').addEventListener('click', async () => {
      await postJSON('/api/scrcpy/stop');
      toast('Mirror stopped', 'ok');
      await refreshState();
    });

    // Gnirehtet
    $('#startGnirehtetBtn').addEventListener('click', async () => {
      try {
        await postJSON('/api/gnirehtet/start');
        toast('USB internet started — accept the VPN prompt on your phone if asked', 'ok');
        await refreshState();
      } catch (err) {
        toast(err.message, 'err');
      }
    });
    $('#stopGnirehtetBtn').addEventListener('click', async () => {
      await postJSON('/api/gnirehtet/stop');
      toast('USB internet stopped', 'ok');
      await refreshState();
    });
    $('#installGnirehtetBtn').addEventListener('click', async () => {
      toast('Installing gnirehtet.apk...', 'ok');
      try {
        await postJSON('/api/gnirehtet/install');
        toast('gnirehtet.apk installed', 'ok');
      } catch (err) {
        toast(err.message, 'err');
      }
    });

    // Wireless ADB & Quick Actions
    $('#enableTcpipBtn').addEventListener('click', async () => {
      try {
        const res = await postJSON('/api/device/action', { action: 'tcpip' });
        if (res.addr) {
          $('#wirelessAddrInput').value = res.addr;
          await postJSON('/api/device/action', { action: 'connect-wireless', addr: res.addr });
          toast(`Wireless ADB connected at ${res.addr} — you can unplug USB now`, 'ok');
          await refreshState();
          return;
        }
        toast(res.message || 'Port 5555 enabled', 'ok');
      } catch (err) {
        toast(err.message, 'err');
      }
    });
    $('#connectWirelessBtn').addEventListener('click', async () => {
      try {
        const res = await postJSON('/api/device/action', { action: 'connect-wireless', addr: $('#wirelessAddrInput').value });
        toast(res.message || 'Connected', 'ok');
        await refreshState();
      } catch (err) {
        toast(err.message, 'err');
      }
    });

    $('#shotBtn').addEventListener('click', async () => {
      try {
        const res = await postJSON('/api/device/screenshot');
        toast(res.clipboard ? 'Screenshot saved & copied to clipboard (Ctrl+V)' : `Screenshot saved: ${res.path}`, 'ok');
      } catch (err) {
        toast(err.message, 'err');
      }
    });

    $('#recordToggleBtn')?.addEventListener('click', async () => {
      const running = !!state.data?.process?.recordingRunning;
      try {
        if (running) {
          await postJSON('/api/scrcpy/record/stop');
          toast('Recording saved to Downloads/RelayDeck/Recordings', 'ok');
        } else {
          await postJSON('/api/scrcpy/record/start');
          toast('Recording started...', 'ok');
        }
        await refreshState();
      } catch (err) {
        toast(err.message, 'err');
      }
    });

    $('#loadAppsBtn')?.addEventListener('click', async () => {
      const btn = $('#loadAppsBtn');
      btn.disabled = true;
      btn.textContent = 'Loading...';
      try {
        const serial = state.data?.selectedSerial || '';
        const res = await api(`/api/apps?serial=${encodeURIComponent(serial)}`);
        const sel = $('#custStartApp');
        const prev = sel.value;
        sel.innerHTML = '<option value="">Launch App (--start-app): None</option>' +
          (res.apps || []).map((a) => `<option value="${esc(a.package)}">${esc(a.name)} (${esc(a.package)})</option>`).join('');
        if (prev) sel.value = prev;
        toast(`Loaded ${(res.apps || []).length} apps`, 'ok');
      } catch (err) {
        toast(err.message, 'err');
      } finally {
        btn.disabled = false;
        btn.textContent = 'Load Apps';
      }
    });

    $$('[data-key]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        try {
          await postJSON('/api/device/action', { action: btn.dataset.key });
        } catch (err) {
          toast(err.message, 'err');
        }
      });
    });

    // File transfer
    $('#openPullDirBtn').addEventListener('click', () => postJSON('/api/device/action', { action: 'open-pull-dir' }).catch((e) => toast(e.message, 'err')));

    const wireDropzone = (zone, input, endpoint, statusEl) => {
      zone.addEventListener('dragover', (e) => {
        e.preventDefault();
        zone.classList.add('dragover');
      });
      zone.addEventListener('dragleave', () => zone.classList.remove('dragover'));
      zone.addEventListener('drop', (e) => {
        e.preventDefault();
        zone.classList.remove('dragover');
        uploadToPhone(e.dataTransfer.files, endpoint, statusEl);
      });
      input.addEventListener('change', () => {
        uploadToPhone(input.files, endpoint, statusEl);
        input.value = '';
      });
    };

    $('#pushBrowseBtn').addEventListener('click', () => $('#pushFileInput').click());
    wireDropzone($('#pushDropzone'), $('#pushFileInput'), '/api/files/push', $('#pushStatusText'));

    $('#apkBrowseBtn').addEventListener('click', () => $('#apkFileInput').click());
    wireDropzone($('#apkDropzone'), $('#apkFileInput'), '/api/files/install-apk', $('#apkStatusText'));

    $$('.chip').forEach((c) => c.addEventListener('click', () => loadFiles(c.dataset.path)));
    $('#refreshFilesBtn').addEventListener('click', () => loadFiles(state.currentRemoteDir));
    $('#fileSearchInput').addEventListener('input', renderFiles);
    $('#dirUpBtn').addEventListener('click', () => {
      if (state.currentRemoteDir === '/sdcard' || state.currentRemoteDir === '/storage/emulated/0') return;
      const parts = state.currentRemoteDir.split('/').filter(Boolean);
      parts.pop();
      const parent = '/' + parts.join('/');
      loadFiles(parent || '/sdcard');
    });

    $('#fileTableBody').addEventListener('click', async (e) => {
      const tr = e.target.closest('tr[data-path]');
      if (!tr) return;
      const p = tr.dataset.path;
      const isDir = tr.dataset.dir === '1';
      const name = tr.dataset.name;

      if (e.target.closest('.file-name-btn') || e.target.closest('.row-open')) {
        if (isDir) loadFiles(p);
        return;
      }
      if (e.target.closest('.row-pull')) {
        toast(`Pulling ${name}...`, 'ok');
        try {
          const res = await postJSON('/api/files/pull', { remotePath: p });
          toast(`Saved to ${res.localPath}`, 'ok');
        } catch (err) {
          toast(err.message, 'err');
        }
        return;
      }
      if (e.target.closest('.row-del')) {
        const ok = await confirmDialog('Delete File', `Delete "${name}" from phone storage?`, 'Delete');
        if (!ok) return;
        try {
          await postJSON('/api/files/delete', { remotePath: p });
          toast(`${name} deleted`, 'ok');
          loadFiles(state.currentRemoteDir);
        } catch (err) {
          toast(err.message, 'err');
        }
      }
    });

    // Bridge & Notes
    $('#sendUrlBtn').addEventListener('click', async () => {
      const url = $('#urlBridgeInput').value.trim();
      if (!url) return;
      try {
        await postJSON('/api/bridge/open-url', { url, saveNote: $('#saveUrlNote').checked });
        toast('Opened on phone', 'ok');
        $('#urlBridgeInput').value = '';
        await refreshState();
      } catch (err) {
        toast(err.message, 'err');
      }
    });

    $('#sendTextBtn').addEventListener('click', async () => {
      const text = $('#textBridgeInput').value;
      if (!text.trim()) return;
      try {
        await postJSON('/api/bridge/type-text', { text, saveNote: $('#saveTextNote').checked });
        toast('Sent text to phone', 'ok');
        await refreshState();
      } catch (err) {
        toast(err.message, 'err');
      }
    });

    $('#saveNoteOnlyBtn').addEventListener('click', async () => {
      const text = $('#textBridgeInput').value.trim();
      if (!text) return;
      try {
        await postJSON('/api/notes', { text, kind: /^https?:\/\//i.test(text) ? 'url' : 'text' });
        toast('Saved to notes', 'ok');
        $('#textBridgeInput').value = '';
        await refreshState();
      } catch (err) {
        toast(err.message, 'err');
      }
    });

    $('#notesList').addEventListener('click', async (e) => {
      const item = e.target.closest('.note-item');
      if (!item) return;
      const id = item.dataset.id;
      const note = (state.data?.config?.quickNotes || []).find((n) => n.id === id);
      if (!note) return;

      if (e.target.closest('.note-copy')) {
        try {
          await postJSON('/api/clipboard/copy', { text: note.text });
          toast('Copied to clipboard', 'ok');
        } catch (_) {
          navigator.clipboard?.writeText(note.text);
          toast('Copied to clipboard', 'ok');
        }
        return;
      }
      if (e.target.closest('.note-open')) {
        try {
          await postJSON('/api/bridge/open-url', { url: note.text, saveNote: false });
          toast('Opened on phone', 'ok');
        } catch (err) {
          toast(err.message, 'err');
        }
        return;
      }
      if (e.target.closest('.note-type')) {
        try {
          await postJSON('/api/bridge/type-text', { text: note.text, saveNote: false });
          toast('Sent text to phone', 'ok');
        } catch (err) {
          toast(err.message, 'err');
        }
        return;
      }
      if (e.target.closest('.note-del')) {
        await api(`/api/notes/${encodeURIComponent(id)}`, { method: 'DELETE' });
        await refreshState();
      }
    });

    // Logs & Settings
    $$('#logTabs .seg-btn').forEach((b) => {
      b.addEventListener('click', () => {
        state.activeLog = b.dataset.log;
        $$('#logTabs .seg-btn').forEach((x) => x.classList.toggle('active', x.dataset.log === state.activeLog));
        refreshLogs();
      });
    });

    $('#clearLogsBtn').addEventListener('click', async () => {
      await postJSON('/api/logs/clear', { target: state.activeLog });
      refreshLogs();
    });

    const redetect = async () => {
      try {
        await postJSON('/api/settings/redetect');
        toast('Tools refreshed', 'ok');
        await refreshState();
      } catch (err) {
        toast(err.message, 'err');
      }
    };
    $('#redetectBtn').addEventListener('click', redetect);
    $('#redetectHeaderBtn').addEventListener('click', redetect);
    $('#setupGuideRefreshBtn')?.addEventListener('click', redetect);
    const setDownloadUI = (p) => {
      const active = !!p?.active;
      const pct = Math.max(0, Math.min(100, Number(p?.percent || 0)));
      const sizeStr = p?.total > 0 ? ` (${formatBytes(p.downloaded)} / ${formatBytes(p.total)})` : '';
      const label = `${p?.step || 'Downloading...'}${sizeStr}`;

      $('#bannerDlWrap')?.classList.toggle('hidden', !active);
      $('#settingsDlWrap')?.classList.toggle('hidden', !active);
      if (active) {
        $('#bannerDlStep').textContent = label;
        $('#bannerDlPct').textContent = `${pct}%`;
        $('#bannerDlBar').style.width = `${pct}%`;
        $('#settingsDlStep').textContent = label;
        $('#settingsDlPct').textContent = `${pct}%`;
        $('#settingsDlBar').style.width = `${pct}%`;
      }
      [$('#autoDownloadBtn'), $('#autoDownloadBannerBtn')].forEach((b) => {
        if (!b) return;
        b.disabled = active;
        b.textContent = active ? `Downloading ${pct}%` : 'Auto Download (Genymobile)';
      });
    };

    const pollDownloadProgress = async () => {
      try {
        const res = await api('/api/tools/progress');
        const p = res.progress || {};
        setDownloadUI(p);
        if (p.active) {
          setTimeout(pollDownloadProgress, 350);
          return;
        }
        if (p.error) {
          toast(p.error, 'err');
        } else if (p.done) {
          toast('Official tools downloaded and ready', 'ok');
          if (res.tools?.dir) $('#cfgToolsDir').value = res.tools.dir;
          await refreshState();
        }
      } catch (err) {
        setDownloadUI({ active: false });
        toast(err.message, 'err');
      }
    };

    const downloadTools = async () => {
      setDownloadUI({ active: true, step: 'Starting download...', percent: 1 });
      try {
        await postJSON('/api/tools/download');
        setTimeout(pollDownloadProgress, 250);
      } catch (err) {
        setDownloadUI({ active: false });
        toast(err.message, 'err');
      }
    };
    $('#autoDownloadBtn')?.addEventListener('click', downloadTools);
    $('#autoDownloadBannerBtn')?.addEventListener('click', downloadTools);

    const pairAdb = async () => {
      toast('Scanning USB & requesting ADB permission...', 'ok');
      try {
        const res = await postJSON('/api/adb/pair');
        const devs = res.devices || [];
        if (!devs.length) {
          toast('No phone detected — check USB cable & USB Debugging', 'err');
        } else if (devs.some((d) => d.state === 'unauthorized')) {
          toast('Phone found — tap Allow on your phone screen', 'ok');
        } else {
          toast('Phone connected via ADB', 'ok');
        }
        await refreshState();
      } catch (err) {
        toast(err.message, 'err');
      }
    };
    $('#pairAdbBtn')?.addEventListener('click', pairAdb);
    $('#setupGuideRefreshBtn')?.removeEventListener('click', redetect);
    $('#setupGuideRefreshBtn')?.addEventListener('click', pairAdb);
    $('#restartAdbBtn').addEventListener('click', async () => {
      toast('Restarting ADB server...', 'ok');
      try {
        await postJSON('/api/adb/restart');
        toast('ADB server restarted', 'ok');
        await refreshState();
      } catch (err) {
        toast(err.message, 'err');
      }
    });
    $('#openToolsDirBtn').addEventListener('click', () => postJSON('/api/device/action', { action: 'open-tools-dir' }).catch((e) => toast(e.message, 'err')));

    $('#saveSettingsBtn').addEventListener('click', async () => {
      try {
        await postJSON('/api/settings', {
          toolsDir: $('#cfgToolsDir').value.trim(),
          pullDir: $('#cfgPullDir').value.trim(),
          autoStopGnirehtet: $('#cfgAutoStop').checked,
          theme: $('#cfgTheme').value,
        });
        toast('Settings saved', 'ok');
        await refreshState();
      } catch (err) {
        toast(err.message, 'err');
      }
    });

    $('#confirmCancelBtn').addEventListener('click', () => closeConfirm(false));
    $('#confirmOkBtn').addEventListener('click', () => closeConfirm(true));
  }

  wireEvents();
  refreshState();
  setInterval(refreshState, 3000);
  setInterval(() => {
    if (state.activeTab === 'log') refreshLogs();
  }, 2000);
})();
