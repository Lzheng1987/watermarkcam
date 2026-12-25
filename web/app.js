/* 水印相机前端逻辑 v1.2（本地模式：预览水印叠加 / 批量操作 / 元数据验真） */
(() => {
  "use strict";

  const $ = (sel) => document.querySelector(sel);
  const $$ = (sel) => document.querySelectorAll(sel);

  const APP_VERSION = "1.0.1";
  const LS_CUSTOM_TEXT = "wm_custom_text";

  const state = {
    overlayTimer: null,       // 相机水印刷新定时器
    position: "left-bottom",
    textColor: "#FFFFFF",
    selectMode: false,
    selected: new Set(),
    albumData: [],            // 当前相册数据
    cfg: null,                // 服务端能力配置 /api/config
    geo: null,                // 逆地理编码结果（地址名称）
    weather: null,            // 天气实况
    storageMode: "client",    // 相册存储位置：client=浏览器本地，server=服务端
  };

  // 地图/天气能力开关
  function mapOn() { return !!(state.cfg && state.cfg.maps && state.cfg.maps.enabled); }
  function weatherOn() { return !!(state.cfg && state.cfg.weather && state.cfg.weather.enabled); }

  // 相册照片是否保存在服务端（由 config.json 的 storage.mode 决定）
  function serverStore() { return state.storageMode === "server"; }

  // 按存储模式刷新页面上的说明文案
  function updateStorageHints() {
    const tip = $("#privacyTip");
    if (tip) {
      tip.textContent = serverStore()
        ? "☁️ 照片会上传到服务端保存（assets/photos），同一服务下的多台设备可共用同一相册。"
        : "🔒 照片仅在浏览器本地处理与保存（IndexedDB），不上传服务器；仅元数据与签名用于服务端验真。";
    }
  }

  // 水印附加信息（地址 / 天气）
  function wmExtra() {
    return {
      address: state.geo ? (state.geo.address || "") : "",
      weather: state.weather ? weatherText(state.weather) : "",
    };
  }
  function weatherText(w) {
    if (!w) return "";
    const parts = [];
    if (w.weather) parts.push(w.weather);
    if (w.temperature !== undefined && w.temperature !== "") parts.push(`${w.temperature}℃`);
    return parts.join(" ");
  }

  // 加载服务端配置（地图/天气开关）
  async function loadConfig() {
    try {
      const c = await api("/api/config");
      state.cfg = c;
      state.storageMode = (c.storage && c.storage.mode === "server") ? "server" : "client";
      const hint = $("#svcHint");
      const wRow = $("#optWeather");
      const aRow = $("#optAddr");
      if (aRow) { aRow.disabled = !mapOn(); }
      if (wRow) { wRow.disabled = !weatherOn(); }
      if (hint) {
        const bits = [];
        bits.push(mapOn() ? `🗺 地图服务：${state.cfg.maps.provider || "已启用"}` : "🗺 地图服务：未启用（config.json 配置密钥）");
        bits.push(weatherOn() ? `🌤 天气：${state.cfg.weather.provider || "已启用"}` : "🌤 天气：未启用");
        bits.push(serverStore() ? "☁️ 照片存储：服务端" : "💾 照片存储：本浏览器");
        hint.innerHTML = bits.join(" ｜ ");
      }
      updateStorageHints();
    } catch (e) {
      // 服务端不可用时静默降级，不影响核心拍照功能
      state.cfg = null;
    }
  }

  // 逆地理编码 + 天气：定位成功后调用
  async function resolveLocation(lat, lng) {
    const status = $("#locStatus");
    const chip = $("#weatherChip");
    if (!mapOn()) return;
    try {
      const geo = await api(`/api/geo/reverse?lat=${encodeURIComponent(lat)}&lng=${encodeURIComponent(lng)}`);
      state.geo = geo.result || null;
      if (state.geo && state.geo.address) {
        status.innerHTML =
          `✅ 定位成功：<b>${lat.toFixed(6)}, ${lng.toFixed(6)}</b>（仅定位可获取，不可修改）<br>` +
          `📍 ${state.geo.address}` +
          (state.geo.poi ? ` <span class="loc-poi">· 近 ${state.geo.poi}</span>` : "");
      }
      refreshOverlay();
    } catch (e) {
      state.geo = null;
      if (status) {
        status.innerHTML =
          `⚠️ 地址解析失败：${e.message || "未知错误"}<br>` +
          `<span class="loc-poi">可访问 <code>/api/maps/selftest</code> 查看诊断与修复建议</span>`;
      }
    }
    if (!weatherOn()) return;
    try {
      const w = await api(`/api/weather?lat=${encodeURIComponent(lat)}&lng=${encodeURIComponent(lng)}`);
      state.weather = w.result || null;
      if (chip && state.weather) {
        const w2 = state.weather;
        chip.style.display = "";
        chip.innerHTML =
          `🌤 ${w2.city || w2.district || ""} ${weatherText(w2)}` +
          (w2.windDir ? ` · ${w2.windDir}${w2.windPower ? " " + w2.windPower : ""}` : "");
      }
      refreshOverlay();
    } catch (e) {
      state.weather = null;
      if (chip) { chip.style.display = "none"; }
    }
  }

  // ================= 安全上下文检测（摄像头需要 HTTPS） =================
  function initSecurityBanner() {
    const banner = $("#secureBanner");
    if (!banner) return;
    if (!window.isSecureContext) {
      const host = location.hostname || "localhost";
      const link = `https://${host}:10002`;
      $("#secureLink").href = link;
      $("#secureLink").textContent = link;
      banner.style.display = "";
    }
  }
  initSecurityBanner();
  loadConfig();

  // ================= 通用工具 =================
  function toast(msg, isErr = false) {
    const t = $("#toast");
    t.textContent = msg;
    t.style.background = isErr ? "rgba(190,50,60,.94)" : "rgba(20,30,50,.92)";
    t.classList.add("show");
    setTimeout(() => t.classList.remove("show"), 2600);
  }

  async function api(url, opts = {}) {
    const res = await fetch(url, opts);
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || `请求失败 (${res.status})`);
    return data;
  }

  function fmtTime(ts) {
    const d = ts ? new Date(ts) : new Date();
    const p = (n) => String(n).padStart(2, "0");
    return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}`;
  }

  function newID() {
    if (crypto.randomUUID) return crypto.randomUUID().replace(/-/g, "");
    return Array.from(crypto.getRandomValues(new Uint8Array(16)))
      .map((b) => b.toString(16).padStart(2, "0")).join("");
  }

  function deviceInfo() {
    const ua = navigator.userAgent;
    let os = "未知系统";
    if (/Android/i.test(ua)) os = "Android";
    else if (/iPhone|iPad/i.test(ua)) os = "iOS";
    else if (/Windows/i.test(ua)) os = "Windows";
    else if (/Mac OS X/i.test(ua)) os = "macOS";
    else if (/Linux/i.test(ua)) os = "Linux";
    const browser = /Edg\//i.test(ua) ? "Edge" : /Chrome\//i.test(ua) ? "Chrome" : /Safari/i.test(ua) ? "Safari" : /Firefox/i.test(ua) ? "Firefox" : "浏览器";
    return `${os} · ${browser}`;
  }

  function loadImage(src) {
    return new Promise((resolve, reject) => {
      const img = new Image();
      img.onload = () => resolve(img);
      img.onerror = () => reject(new Error("图片加载失败"));
      img.src = src;
    });
  }

  function canvasToBlob(canvas, type = "image/png") {
    return new Promise((resolve, reject) => {
      canvas.toBlob((b) => (b ? resolve(b) : reject(new Error("图片编码失败"))), type);
    });
  }

  function currentSettings() {
    return {
      showDateTime: $("#optTime").checked,
      showGPS: $("#optGps").checked,
      showAddress: $("#optAddr") ? $("#optAddr").checked : false,
      showWeather: $("#optWeather") ? $("#optWeather").checked : false,
      customText: $("#inpCustom").value,
      position: state.position,
      fontScale: parseInt($("#inpFont").value, 10),
      textColor: state.textColor,
      barColor: "#00000099",
      showBar: $("#optBar").checked,
      borderRadius: 10,
    };
  }

  function currentGeo() {
    const lat = parseFloat($("#inpLat").value) || 0;
    const lng = parseFloat($("#inpLng").value) || 0;
    return { latitude: lat, longitude: lng };
  }

  // ================= 加密工具（WebCrypto） =================
  async function sha256Bytes(bytes) {
    const buf = await crypto.subtle.digest("SHA-256", bytes);
    return new Uint8Array(buf);
  }
  function bytesToHex(bytes) {
    return Array.from(bytes).map((b) => b.toString(16).padStart(2, "0")).join("");
  }

  // ================= LSB 隐写（与服务端 Go 格式互操作） =================
  function toBits(bytes) {
    const bits = new Uint8Array(bytes.length * 8);
    let k = 0;
    for (let i = 0; i < bytes.length; i++) {
      for (let j = 7; j >= 0; j--) bits[k++] = (bytes[i] >> j) & 1;
    }
    return bits;
  }
  function fromBits(bits, nBytes) {
    const out = new Uint8Array(nBytes);
    for (let i = 0; i < nBytes; i++) {
      let b = 0;
      for (let j = 0; j < 8; j++) b = (b << 1) | bits[i * 8 + j];
      out[i] = b;
    }
    return out;
  }
  async function buildStegoPayload(dataBytes) {
    const sum = await sha256Bytes(dataBytes);
    const payload = new Uint8Array(9 + dataBytes.length + 32);
    payload.set([0x57, 0x4d, 0x31, 0x00], 0); // "WM1\0"
    payload[4] = 1;
    payload[5] = (dataBytes.length >> 24) & 0xff;
    payload[6] = (dataBytes.length >> 16) & 0xff;
    payload[7] = (dataBytes.length >> 8) & 0xff;
    payload[8] = dataBytes.length & 0xff;
    payload.set(dataBytes, 9);
    payload.set(sum, 9 + dataBytes.length);
    return payload;
  }
  function embedLSB(imgData, payload) {
    const bits = toBits(payload);
    const d = imgData.data;
    if (d.length / 4 * 3 < bits.length) return false;
    let idx = 0;
    for (let i = 0; i < d.length && idx < bits.length; i += 4) {
      for (let c = 0; c < 3 && idx < bits.length; c++, idx++) {
        const p = i + c;
        d[p] = bits[idx] ? (d[p] | 1) : (d[p] & 0xfe);
      }
    }
    return true;
  }
  async function extractLSB(imgData) {
    const d = imgData.data;
    const bits = new Uint8Array(Math.floor(d.length / 4) * 3);
    let k = 0;
    for (let i = 0; i < d.length; i += 4) {
      for (let c = 0; c < 3; c++) bits[k++] = d[i + c] & 1;
    }
    const minBytes = 9 + 32;
    if (bits.length < minBytes * 8) return null;
    const header = fromBits(bits, minBytes);
    if (header[0] !== 0x57 || header[1] !== 0x4d || header[2] !== 0x31 || header[3] !== 0) return null;
    const dataLen = header[5] * 0x1000000 + header[6] * 0x10000 + header[7] * 0x100 + header[8];
    if (dataLen <= 0 || dataLen > 20000) return null;
    const totalLen = 9 + dataLen + 32;
    if (bits.length < totalLen * 8) return null;
    const full = fromBits(bits, totalLen);
    const data = full.slice(9, 9 + dataLen);
    const expect = full.slice(9 + dataLen, 9 + dataLen + 32);
    const sum = await sha256Bytes(data);
    if (bytesToHex(sum) !== bytesToHex(expect)) {
      throw new Error("隐写数据校验失败，图片可能被修改过");
    }
    return data;
  }

  // ================= 水印渲染（canvas） =================
  function weekCN(ts) {
    const d = new Date((ts || "").replace(" ", "T") || Date.now());
    return ["星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"][d.getDay()];
  }
  function formatGPS(lat, lng) {
    if (!lat && !lng) return "";
    const ns = lat < 0 ? "S" : "N", ew = lng < 0 ? "W" : "E";
    return `${ns} ${Math.abs(lat).toFixed(6)}°  ${ew} ${Math.abs(lng).toFixed(6)}°`;
  }
  function buildWmLines(photo, s) {
    const lines = [];
    if (s.showDateTime) lines.push({ text: `${photo.shotAt} ${weekCN(photo.shotAt)}`, size: 1 });
    if (s.showGPS && (photo.latitude || photo.longitude)) {
      const g = formatGPS(photo.latitude, photo.longitude);
      if (g) lines.push({ text: g, size: 0.86 });
    }
    if (s.showAddress && photo.address) {
      lines.push({ text: `📍 ${photo.address}`, size: 0.86 });
    }
    if (s.showWeather && photo.weather) {
      lines.push({ text: `🌤 ${photo.weather}`, size: 0.86 });
    }
    if (s.customText) {
      String(s.customText).split("\n").forEach((ln) => {
        const t = ln.trim();
        if (t) lines.push({ text: t, size: 0.86 });
      });
    }
    return lines;
  }
  function roundRect(ctx, x, y, w, h, r) {
    if (ctx.roundRect) { ctx.beginPath(); ctx.roundRect(x, y, w, h, r); return; }
    ctx.beginPath();
    ctx.moveTo(x + r, y);
    ctx.arcTo(x + w, y, x + w, y + h, r);
    ctx.arcTo(x + w, y + h, x, y + h, r);
    ctx.arcTo(x, y + h, x, y, r);
    ctx.arcTo(x, y, x + w, y, r);
    ctx.closePath();
  }
  // 只绘制水印文字层（透明背景），W/H 为目标画布尺寸
  function renderWmToCtx(ctx, W, H, photo, s) {
    const lines = buildWmLines(photo, s);
    if (!lines.length) return 0;
    const fontStack = `"Microsoft YaHei","PingFang SC","Noto Sans CJK SC",sans-serif`;
    const short = Math.min(W, H);
    const scale = (s.fontScale || 25) / 25;
    const base = Math.max(10, short * 0.032 * scale);
    const padX = base * 0.6, padY = base * 0.45, gap = base * 0.18;

    let maxW = 0;
    const measured = lines.map((ln) => {
      const px = base * ln.size;
      ctx.font = `bold ${px}px ${fontStack}`;
      const w = ctx.measureText(ln.text).width;
      maxW = Math.max(maxW, w);
      return { ...ln, px, w, h: px * 1.25 };
    });

    const barW = maxW + padX * 2;
    const barH = padY * 2 + gap * (measured.length - 1) + measured.reduce((s2, ln) => s2 + ln.h, 0);
    const margin = base * 0.5;
    let barX, barY;
    switch (s.position) {
      case "right-bottom": barX = W - barW - margin; barY = H - barH - margin; break;
      case "left-top": barX = margin; barY = margin; break;
      case "right-top": barX = W - barW - margin; barY = margin; break;
      default: barX = margin; barY = H - barH - margin; // left-bottom
    }
    barX = Math.max(0, barX); barY = Math.max(0, barY);

    if (s.showBar) {
      ctx.fillStyle = s.barColor || "rgba(0,0,0,0.6)";
      roundRect(ctx, barX, barY, barW, barH, Math.min(s.borderRadius || 10, barH / 2));
      ctx.fill();
    }
    ctx.textBaseline = "top";
    ctx.fillStyle = s.textColor;
    let ty = barY + padY;
    for (const ln of measured) {
      ctx.font = `bold ${ln.px}px ${fontStack}`;
      ctx.fillText(ln.text, barX + padX, ty);
      ty += ln.h + gap;
    }
    return lines.length;
  }

  // ================= Tab 切换 =================
  $$(".tab").forEach((tab) => {
    tab.addEventListener("click", () => {
      $$(".tab").forEach((t) => t.classList.remove("active"));
      tab.classList.add("active");
      $$(".page").forEach((p) => (p.style.display = "none"));
      $("#page-" + tab.dataset.tab).style.display = "";
      if (tab.dataset.tab === "album") refreshAlbum();
      if (tab.dataset.tab !== "shoot") stopCamera();
    });
  });

  // ================= 相机与水印实时叠加 =================
  let stream = null;
  const video = $("#cameraVideo");
  const overlay = $("#wmOverlay");

  // 刷新相机叠加层水印（每秒）
  function refreshOverlay() {
    if (!overlay.style.display || overlay.style.display === "none") return;
    const octx = overlay.getContext("2d");
    const W = overlay.width, H = overlay.height;
    octx.clearRect(0, 0, W, H);
    const geo = currentGeo();
    renderWmToCtx(octx, W, H, {
      shotAt: fmtTime(),
      latitude: geo.latitude,
      longitude: geo.longitude,
      ...wmExtra(),
    }, currentSettings());
  }

  function startOverlay(videoEl) {
    overlay.width = videoEl.videoWidth || 1280;
    overlay.height = videoEl.videoHeight || 720;
    overlay.style.display = "block";
    refreshOverlay();
    if (state.overlayTimer) clearInterval(state.overlayTimer);
    state.overlayTimer = setInterval(refreshOverlay, 1000);
  }

  function stopOverlay() {
    if (state.overlayTimer) { clearInterval(state.overlayTimer); state.overlayTimer = null; }
    overlay.style.display = "none";
  }

  $("#btnStartCamera").addEventListener("click", async () => {
    const btn = $("#btnStartCamera");
    try {
      if (!navigator.mediaDevices?.getUserMedia) throw new Error("当前浏览器不支持摄像头接口");
      if (!window.isSecureContext) throw new Error("非安全环境无法调用摄像头（需要 HTTPS）");
      btn.disabled = true;
      btn.textContent = "⏳ 正在打开摄像头…";
      stream = await navigator.mediaDevices.getUserMedia({
        video: { facingMode: "environment", width: { ideal: 1920 }, height: { ideal: 1080 } },
        audio: false,
      });
      video.srcObject = stream;
      video.style.display = "block";
      $("#emptyState").style.display = "none";
      $("#previewImg").style.display = "none";
      $("#btnCapture").style.display = "";
      btn.textContent = "🎥 相机已开启";
      await video.play().catch(() => {});
      startOverlay(video);
      // 定位（若未获取）
      if (!$("#inpLat").value) tryLocate(true);
    } catch (err) {
      btn.textContent = "🎥 打开相机";
      btn.disabled = false;
      if (!window.isSecureContext) {
        toast("浏览器禁止在非 HTTPS 页面调用摄像头", true);
        $("#secureBanner").style.display = "";
        scrollTo({ top: 0, behavior: "smooth" });
      } else {
        toast("无法打开相机：" + (err.message || err), true);
      }
    }
  });

  // ================= 拍照 = 生成水印照片（一步完成，所见即所得） =================
  $("#btnCapture").addEventListener("click", captureAndGenerate);

  async function captureAndGenerate() {
    if (!video.videoWidth) return toast("相机尚未就绪", true);
    const btn = $("#btnCapture");
    const status = $("#genStatus");
    btn.disabled = true;
    btn.textContent = "⏳ 正在处理…";
    status.textContent = "⏳ 拍摄并生成水印照片…";
    status.className = "gen-status";
    $("#btnDownloadInline").style.display = "none";

    try {
      // 1. 拍摄原图
      const raw = document.createElement("canvas");
      raw.width = video.videoWidth;
      raw.height = video.videoHeight;
      raw.getContext("2d").drawImage(video, 0, 0);

      // 2. 渲染水印（与预览叠加层完全一致）
      const canvas = document.createElement("canvas");
      canvas.width = raw.width;
      canvas.height = raw.height;
      const ctx = canvas.getContext("2d");
      ctx.drawImage(raw, 0, 0);
      const geo = currentGeo();
      const settings = currentSettings();
      const shotAt = fmtTime();
      renderWmToCtx(ctx, canvas.width, canvas.height, {
        shotAt,
        latitude: geo.latitude,
        longitude: geo.longitude,
        ...wmExtra(),
      }, settings);

      // 3. 计算隐写前图片哈希
      status.textContent = "⏳ 计算图片哈希…";
      const blob1 = await canvasToBlob(canvas);
      const sha256hex = bytesToHex(await sha256Bytes(await blob1.arrayBuffer()));

      const id = newID();
      const meta = {
        app: "水印相机",
        version: APP_VERSION,
        photoId: id,
        shotAt,
        latitude: geo.latitude,
        longitude: geo.longitude,
        location: settings.showAddress ? (state.geo ? state.geo.address || "" : "") : "",   // 地址（参与签名）
        customText: settings.customText,   // 自定义水印文字参与签名
        weather: settings.showWeather ? weatherText(state.weather) : "",                     // 天气（非空时参与签名）
        device: deviceInfo(),
        sha256: sha256hex,
        width: canvas.width,
        height: canvas.height,
        createdAt: new Date().toISOString(),
      };

      // 4. 服务端签名（仅上传元数据）
      status.textContent = "⏳ 申请服务端防伪签名…";
      const { sig } = await api("/api/sign", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ meta }),
      });
      meta.sig = sig;

      // 5. 本地 LSB 隐写
      status.textContent = "⏳ 嵌入隐写信息…";
      const imgData = ctx.getImageData(0, 0, canvas.width, canvas.height);
      const payload = await buildStegoPayload(new TextEncoder().encode(JSON.stringify(meta)));
      if (!embedLSB(imgData, payload)) throw new Error("图片尺寸过小，无法容纳隐写信息");
      ctx.putImageData(imgData, 0, 0);
      const finalBlob = await canvasToBlob(canvas);

      // 6. 保存到相册：storage.mode = server 时上传到服务端，否则存浏览器 IndexedDB
      let savedTo = "";
      if (serverStore()) {
        status.textContent = "⏳ 上传照片到服务端相册…";
        const fd = new FormData();
        fd.append("file", finalBlob, `${id}.png`);
        fd.append("meta", JSON.stringify(meta));
        fd.append("settings", JSON.stringify(settings));
        await api("/api/photos/store", { method: "POST", body: fd });
        savedTo = "服务端相册";
      } else {
        const record = {
          id,
          blob: finalBlob,
          shotAt,
          latitude: geo.latitude,
          longitude: geo.longitude,
          device: deviceInfo(),
          width: canvas.width,
          height: canvas.height,
          sha256: meta.sha256,
          meta,
          createdAt: new Date().toISOString(),
        };
        await idb.add(record);

        // 登记元数据（不传图片）
        status.textContent = "⏳ 登记元数据到服务端…";
        try {
          await api("/api/register", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify({ meta }),
          });
        } catch (e) {
          console.warn("登记失败：", e);
        }
        savedTo = "本地相册";
      }

      // 7. 展示结果：下载按钮（拍照按钮旁）+ 状态提示
      const objUrl = URL.createObjectURL(finalBlob);
      $("#btnDownloadInline").href = objUrl;
      $("#btnDownloadInline").setAttribute("download", `watermark_${id}.png`);
      $("#btnDownloadInline").style.display = "";
      status.textContent = serverStore()
        ? "✅ 已保存到服务端相册"
        : "✅ 已保存到本地相册并完成服务端登记";
      status.className = "gen-status ok";
      toast(`✅ 水印照片已生成，保存在${savedTo}`);
    } catch (err) {
      status.textContent = "❌ " + err.message;
      status.className = "gen-status error";
    } finally {
      btn.disabled = false;
      btn.textContent = "📷 再拍一张";
    }
  }

  function stopCamera() {
    if (stream) { stream.getTracks().forEach((t) => t.stop()); stream = null; }
    video.style.display = "none";
    $("#btnCapture").style.display = "none";
    $("#btnDownloadInline").style.display = "none";
    $("#btnStartCamera").textContent = "🎥 打开相机";
    $("#btnStartCamera").disabled = false;
    stopOverlay();
  }

  // ================= 定位（只读，仅由定位获取） =================
  function tryLocate(silent = false) {
    const btn = $("#btnLocate");
    const status = $("#locStatus");
    if (!navigator.geolocation || !window.isSecureContext) {
      status.textContent = "⚠ 定位不可用（需 HTTPS 访问）";
      return;
    }
    btn.disabled = true;
    status.textContent = "正在定位…";
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        const la = pos.coords.latitude, ln = pos.coords.longitude;
        $("#inpLat").value = la.toFixed(6);
        $("#inpLng").value = ln.toFixed(6);
        status.textContent = `✅ 定位成功：${la.toFixed(6)}, ${ln.toFixed(6)}（仅定位可获取，不可修改）`;
        btn.disabled = false;
        refreshOverlay();
        // 解析地址名称 + 天气（需服务端配置了地图密钥）
        resolveLocation(la, ln);
      },
      () => {
        btn.disabled = false;
        if (!silent) status.textContent = "❌ 定位失败，请检查浏览器定位权限后重试";
      },
      { enableHighAccuracy: true, timeout: 8000 }
    );
  }
  $("#btnLocate").addEventListener("click", () => tryLocate(false));

  // ================= 水印设置交互 =================
  $("#inpFont").addEventListener("input", () => {
    $("#fontScaleVal").textContent = $("#inpFont").value + "%";
    refreshOverlay();
  });
  $$(".pos-btn").forEach((b) => {
    b.addEventListener("click", () => {
      $$(".pos-btn").forEach((x) => x.classList.remove("active"));
      b.classList.add("active");
      state.position = b.dataset.pos;
      refreshOverlay();
    });
  });
  $("#colorRow").addEventListener("click", (e) => {
    const dot = e.target.closest(".color-dot");
    if (!dot) return;
    $$(".color-dot").forEach((x) => x.classList.remove("active"));
    dot.classList.add("active");
    state.textColor = dot.dataset.color;
    refreshOverlay();
  });
  ["optTime", "optGps", "optBar", "optAddr", "optWeather"].forEach((id) => {
    const el = $("#" + id);
    if (el) el.addEventListener("change", refreshOverlay);
  });

  // 自定义文字：localStorage 持久化 + 实时刷新叠加层
  (function initCustomText() {
    const ta = $("#inpCustom");
    ta.value = localStorage.getItem(LS_CUSTOM_TEXT) || "";
    ta.addEventListener("input", () => {
      localStorage.setItem(LS_CUSTOM_TEXT, ta.value);
      refreshOverlay();
    });
  })();

  // ================= 水印设置折叠（按钮切换） =================
  $("#btnToggleSettings").addEventListener("click", () => {
    const panel = $("#settingsPanel");
    const btn = $("#btnToggleSettings");
    const open = panel.style.display !== "none";
    panel.style.display = open ? "none" : "";
    btn.textContent = open ? "⚙️ 水印设置" : "📋 收起设置";
    if (!open) scrollTo({ top: document.body.scrollHeight, behavior: "smooth" });
  });

  function metaRows(rows) {
    return rows.map(([k, v]) => `<div class="row"><span class="k">${k}</span><span class="v">${v || "—"}</span></div>`).join("");
  }

  // ================= 本地相册（IndexedDB） =================
  const idb = {
    db: null,
    open() {
      return new Promise((resolve, reject) => {
        if (this.db) return resolve(this.db);
        const req = indexedDB.open("watermarkcam", 1);
        req.onupgradeneeded = () => {
          const db = req.result;
          if (!db.objectStoreNames.contains("photos")) {
            const st = db.createObjectStore("photos", { keyPath: "id" });
            st.createIndex("createdAt", "createdAt");
          }
        };
        req.onsuccess = () => { this.db = req.result; resolve(this.db); };
        req.onerror = () => reject(req.error);
      });
    },
    async add(rec) {
      const db = await this.open();
      return new Promise((res, rej) => {
        const tx = db.transaction("photos", "readwrite");
        tx.objectStore("photos").put(rec);
        tx.oncomplete = () => res();
        tx.onerror = () => rej(tx.error);
      });
    },
    async list() {
      const db = await this.open();
      return new Promise((res, rej) => {
        const tx = db.transaction("photos", "readonly");
        const req = tx.objectStore("photos").getAll();
        req.onsuccess = () => res(req.result.sort((a, b) => b.createdAt.localeCompare(a.createdAt)));
        req.onerror = () => rej(req.error);
      });
    },
    async del(id) {
      const db = await this.open();
      return new Promise((res, rej) => {
        const tx = db.transaction("photos", "readwrite");
        tx.objectStore("photos").delete(id);
        tx.oncomplete = () => res();
        tx.onerror = () => rej(tx.error);
      });
    },
  };

  // 服务端相册列表 → 转成与本地记录一致的展示结构
  async function listServerPhotos() {
    const r = await api("/api/photos?page=1&pageSize=100");
    return (r.items || []).map((p) => {
      let meta = null;
      try { meta = p.stegoData ? JSON.parse(p.stegoData) : null; } catch (e) { meta = null; }
      const src = "/assets/photos/" + p.fileName;
      return {
        id: p.id,
        storage: "server",
        src,
        thumb: p.thumbName ? "/assets/thumbs/" + p.thumbName : src,
        blob: null,
        shotAt: p.shotAt,
        latitude: p.latitude,
        longitude: p.longitude,
        device: p.deviceInfo,
        width: p.width,
        height: p.height,
        sha256: p.sha256,
        createdAt: p.createdAt,
        meta,
      };
    });
  }

  // 删除一张照片：按存储模式走不同通道
  async function removePhoto(id) {
    if (serverStore()) {
      await api(`/api/photos/${id}`, { method: "DELETE" });
    } else {
      await idb.del(id);
    }
  }

  // 取得照片二进制（打包下载用）：本地直接取 blob，服务端需先拉取
  async function blobOf(rec) {
    if (rec.blob) return rec.blob;
    const res = await fetch(rec.src);
    if (!res.ok) throw new Error(`下载照片失败 (${res.status})`);
    return await res.blob();
  }

  // ================= 相册（数量在功能区 + 批量操作 + 打包下载） =================
  async function refreshAlbum() {
    const grid = $("#albumGrid");
    try {
      if (serverStore()) {
        state.albumData = await listServerPhotos();
        $("#albumTotal").textContent = `服务端相册 ${state.albumData.length} 张（多设备共用）`;
      } else {
        state.albumData = (await idb.list()).map((r) => ({ ...r, storage: "local" }));
        $("#albumTotal").textContent = `本地相册 ${state.albumData.length} 张（仅本浏览器）`;
      }
      grid.innerHTML = "";
      if (!state.albumData.length) {
        grid.innerHTML = serverStore()
          ? '<div class="grid-empty">服务端相册为空，去「拍摄」页拍一张水印照片吧 📷</div>'
          : '<div class="grid-empty">本地相册为空，去「拍摄」页拍一张水印照片吧 📷</div>';
        return;
      }
      state.albumData.forEach((rec) => {
        const objUrl = rec.storage === "server" ? (rec.thumb || rec.src) : URL.createObjectURL(rec.blob);
        const card = document.createElement("div");
        card.className = "photo-card";
        const checked = state.selected.has(rec.id) ? "checked" : "";
        card.innerHTML = `
          <input type="checkbox" class="sel-check" data-id="${rec.id}" ${checked}>
          <img src="${objUrl}" alt="照片" loading="lazy">
          <div class="cap">
            <div class="cap-time">${rec.shotAt}</div>
            <div class="cap-sub">${(rec.meta && rec.meta.customText) ? rec.meta.customText.replace(/\n/g, " ／ ") : ""}</div>
          </div>`;
        card.addEventListener("click", (e) => {
          if (state.selectMode) return; // 选择模式下点击由 checkbox 处理
          openDetail(rec);
        });
        const cb = card.querySelector(".sel-check");
        cb.addEventListener("change", () => {
          if (cb.checked) { state.selected.add(rec.id); card.classList.add("selected"); }
          else { state.selected.delete(rec.id); card.classList.remove("selected"); }
          updateSelUI();
        });
        if (state.selectMode) card.classList.add("select-mode");
        if (state.selected.has(rec.id)) card.classList.add("selected");
        grid.appendChild(card);
      });
    } catch (e) {
      $("#albumGrid").innerHTML = '<div class="grid-empty">加载失败：' + e.message + "</div>";
    }
  }

  function updateSelUI() {
    const n = state.selected.size;
    $("#selCount").textContent = n;
    $("#zipCount").textContent = n;
    $("#btnDeleteSel").style.display = n ? "" : "none";
    $("#btnDownloadZip").style.display = n ? "" : "none";
  }

  function setSelectMode(on) {
    state.selectMode = on;
    if (!on) state.selected.clear();
    $("#btnBatch").style.display = on ? "none" : "";
    $("#btnBatchCancel").style.display = on ? "" : "none";
    $("#btnSelectAll").style.display = on ? "" : "none";
    updateSelUI();
    refreshAlbum();
  }
  $("#btnBatch").addEventListener("click", () => setSelectMode(true));
  $("#btnBatchCancel").addEventListener("click", () => setSelectMode(false));
  $("#btnSelectAll").addEventListener("click", () => {
    state.albumData.forEach((r) => state.selected.add(r.id));
    updateSelUI();
    refreshAlbum();
  });

  // 批量删除
  $("#btnDeleteSel").addEventListener("click", async () => {
    const n = state.selected.size;
    if (!n) return;
    if (!confirm(`确定删除选中的 ${n} 张照片吗？删除后无法恢复。`)) return;
    try {
      for (const id of state.selected) await removePhoto(id);
      toast(`已删除 ${n} 张`);
      setSelectMode(false);
      refreshAlbum();
    } catch (e) {
      toast("删除失败：" + e.message, true);
    }
  });

  // ================= 打包下载（ZIP，store 无压缩） =================
  function crc32(buf) {
    let table = crc32.table;
    if (!table) {
      table = crc32.table = new Int32Array(256);
      for (let n = 0; n < 256; n++) {
        let c = n;
        for (let k = 0; k < 8; k++) c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
        table[n] = c;
      }
    }
    let c = -1;
    for (let i = 0; i < buf.length; i++) c = table[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
    return (c ^ -1) >>> 0;
  }

  async function makeZip(entries) {
    const enc = new TextEncoder();
    const parts = [];
    const central = [];
    let offset = 0;
    for (const { name, blob } of entries) {
      const nameBytes = enc.encode(name);
      const data = new Uint8Array(await blob.arrayBuffer());
      const crc = crc32(data);
      const localLen = 30 + nameBytes.length;
      const lh = new Uint8Array(localLen);
      const dv = new DataView(lh.buffer);
      dv.setUint32(0, 0x04034b50, true);
      dv.setUint16(4, 20, true);
      dv.setUint16(6, 0, true);
      dv.setUint16(8, 0, true);
      dv.setUint16(10, 0, true);
      dv.setUint16(12, 0x21, true);
      dv.setUint32(14, crc, true);
      dv.setUint32(18, data.length, true);
      dv.setUint32(22, data.length, true);
      dv.setUint16(26, nameBytes.length, true);
      dv.setUint16(28, 0, true);
      lh.set(nameBytes, 30);
      parts.push(lh, data);
      central.push({ nameBytes, crc, dataLen: data.length, offset });
      offset += localLen + data.length;
    }
    const cdStart = offset;
    const cdParts = [];
    let cdLen = 0;
    for (const c of central) {
      const ch = new Uint8Array(46 + c.nameBytes.length);
      const dv = new DataView(ch.buffer);
      dv.setUint32(0, 0x02014b50, true);
      dv.setUint16(4, 20, true);
      dv.setUint16(6, 20, true);
      dv.setUint16(8, 0, true);
      dv.setUint16(10, 0, true);
      dv.setUint16(12, 0, true);
      dv.setUint16(14, 0x21, true);
      dv.setUint32(16, c.crc, true);
      dv.setUint32(20, c.dataLen, true);
      dv.setUint32(24, c.dataLen, true);
      dv.setUint16(28, c.nameBytes.length, true);
      dv.setUint32(42, c.offset, true);
      ch.set(c.nameBytes, 46);
      cdParts.push(ch);
      cdLen += ch.length;
    }
    const eocd = new Uint8Array(22);
    const ev = new DataView(eocd.buffer);
    ev.setUint32(0, 0x06054b50, true);
    ev.setUint16(8, central.length, true);
    ev.setUint16(10, central.length, true);
    ev.setUint32(12, cdLen, true);
    ev.setUint32(16, cdStart, true);
    return new Blob([...parts, ...cdParts, eocd], { type: "application/zip" });
  }

  $("#btnDownloadZip").addEventListener("click", async () => {
    const ids = [...state.selected];
    if (!ids.length) return;
    const btn = $("#btnDownloadZip");
    btn.disabled = true;
    try {
      const entries = [];
      for (const id of ids) {
        const rec = state.albumData.find((r) => r.id === id);
        if (!rec) continue;
        entries.push({
          name: `watermark_${String(rec.shotAt).replace(/[: ]/g, "-")}_${rec.id.slice(0, 8)}.png`,
          blob: await blobOf(rec),
        });
      }
      const zip = await makeZip(entries);
      const url = URL.createObjectURL(zip);
      const a = document.createElement("a");
      a.href = url;
      a.download = `水印照片_${fmtTime().replace(/[: ]/g, "-")}.zip`;
      a.click();
      setTimeout(() => URL.revokeObjectURL(url), 5000);
      toast(`已打包 ${entries.length} 张照片`);
    } catch (e) {
      toast("打包失败：" + e.message, true);
    } finally {
      btn.disabled = false;
    }
  });

  // ================= 详情弹窗 =================
  function openDetail(rec) {
    const src = rec.src || URL.createObjectURL(rec.blob);
    $("#detailImg").src = (rec.storage === "server" && rec.thumb) ? rec.thumb : src;
    $("#detailMeta").innerHTML = metaRows([
      ["照片 ID", rec.id],
      ["存储位置", rec.storage === "server" ? "☁️ 服务端相册" : "💾 本浏览器本地"],
      ["拍摄时间", rec.shotAt],
      ["经纬度", rec.latitude || rec.longitude ? `${rec.latitude.toFixed(6)}, ${rec.longitude.toFixed(6)}` : "—"],
      ["设备", rec.device || "—"],
      ["尺寸", `${rec.width} × ${rec.height}`],
      ["水印文字", (rec.meta && rec.meta.customText) ? rec.meta.customText : "—"],
      ["SHA-256", rec.sha256],
      ["签名", rec.meta?.sig ? rec.meta.sig.slice(0, 24) + "…" : "—"],
      ["创建时间", rec.createdAt],
    ]);
    $("#detailDownload").href = src;
    $("#detailDownload").setAttribute("download", `watermark_${rec.id}.png`);
    $("#detailModal").dataset.id = rec.id;
    $("#detailModal").style.display = "flex";
  }

  $("#btnCloseModal").addEventListener("click", () => ($("#detailModal").style.display = "none"));
  $("#detailModal").addEventListener("click", (e) => {
    if (e.target === $("#detailModal")) $("#detailModal").style.display = "none";
  });

  $("#btnDelete").addEventListener("click", async () => {
    const id = $("#detailModal").dataset.id;
    if (!id) return;
    if (!confirm(rec && rec.storage === "server"
      ? "确定从服务端相册删除这张照片吗？删除后无法恢复。"
      : "确定从本地相册删除这张照片吗？删除后无法恢复。")) return;
    try {
      await removePhoto(id);
      toast("已删除");
      $("#detailModal").style.display = "none";
      refreshAlbum();
    } catch (e) {
      toast("删除失败：" + e.message, true);
    }
  });

  // ================= 验真（前端提取，仅上传元数据） =================
  const dropZone = $("#dropZone");
  const verifyInput = $("#verifyInput");
  dropZone.addEventListener("click", () => verifyInput.click());
  ["dragover", "dragenter"].forEach((ev) =>
    dropZone.addEventListener(ev, (e) => { e.preventDefault(); dropZone.classList.add("drag"); }));
  ["dragleave", "drop"].forEach((ev) =>
    dropZone.addEventListener(ev, (e) => { e.preventDefault(); dropZone.classList.remove("drag"); }));
  dropZone.addEventListener("drop", (e) => {
    const f = e.dataTransfer.files[0];
    if (f && f.type.startsWith("image/")) verify(f);
  });
  verifyInput.addEventListener("change", (e) => {
    const f = e.target.files[0];
    if (f) verify(f);
    e.target.value = "";
  });

  async function verify(file) {
    $("#verifyResult").style.display = "none";
    $("#verifyPreview").style.display = "";
    const objUrl = URL.createObjectURL(file);
    $("#verifyImg").src = objUrl;
    $("#verifyResult").innerHTML = '<div class="gen-status" style="text-align:left">⏳ 本机提取隐写信息 → 校验完整性 → 上传元数据与服务端比对…</div>';
    $("#verifyResult").style.display = "";

    try {
      const img = await loadImage(objUrl);
      const canvas = document.createElement("canvas");
      canvas.width = img.naturalWidth;
      canvas.height = img.naturalHeight;
      const ctx = canvas.getContext("2d");
      ctx.drawImage(img, 0, 0);
      const imgData = ctx.getImageData(0, 0, canvas.width, canvas.height);

      let meta = null;
      let corruptMsg = null;
      try {
        const data = await extractLSB(imgData);
        if (data) meta = JSON.parse(new TextDecoder().decode(data));
      } catch (e) {
        corruptMsg = e.message;
      }

      if (!meta) {
        renderVerifyResult({
          verdict: "no_stego",
          verdictLabel: "未检测到隐写信息",
          message: corruptMsg
            ? "图片中检测到隐写痕迹，但隐写数据校验失败（" + corruptMsg + "）。图片很可能被编辑、裁剪或二次保存过。"
            : "该图片不含本工具的隐写验证信息，可能：① 非本工具生成；② 经过有损压缩（如微信/QQ传输）；③ 被裁剪或重新保存。请上传本工具导出的 PNG 原图验证。",
          verifiedAt: new Date().toISOString(),
        });
        return;
      }

      const r = await api("/api/verify-meta", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ meta }),
      });
      renderVerifyResult(r);
    } catch (err) {
      $("#verifyResult").innerHTML = `<div class="gen-status error">❌ 验真失败：${err.message}</div>`;
    }
  }

  function renderVerifyResult(r) {
    const cls = "vr-" + (r.verdict || "unknown");
    const icons = { genuine: "✔", reencoded: "⚠", tampered: "✘", forged: "✘", no_stego: "？", corrupt: "✘", modified: "⚠" };
    const meta = r.extractedMeta || {};

    let rows;
    if (meta && meta.photoId) {
      rows = metaRows([
        ["照片 ID", meta.photoId],
        ["拍摄时间", meta.shotAt],
        ["经纬度", meta.latitude || meta.longitude ? `${meta.latitude.toFixed(6)}, ${meta.longitude.toFixed(6)}` : "—"],
        ["设备", meta.device || "—"],
        ["尺寸", `${meta.width} × ${meta.height}`],
        ["水印文字", meta.customText ? meta.customText.replace(/\n/g, " ／ ") : "—"],
        ...(meta.location ? [["拍摄地址", meta.location]] : []),
        ...(meta.weather ? [["拍摄天气", meta.weather]] : []),
        ["生成时间", meta.createdAt],
        ["SHA-256", meta.sha256],
        ["防伪签名", meta.sig ? meta.sig.slice(0, 24) + "…" : "—"],
      ]);
    } else {
      rows = '<div class="gen-status" style="text-align:left">无隐写元数据可提取</div>';
    }

    const badges = [
      r.metaConsistent !== undefined
        ? `<span class="vr-badge ${r.metaConsistent ? "ok" : "bad"}">元数据${r.metaConsistent ? "一致" : "不一致"}</span>` : "",
      r.dbRecord
        ? `<span class="vr-badge ok">服务端有登记记录</span>`
        : `<span class="vr-badge warn">服务端无登记记录</span>`,
      `<span class="vr-badge ${r.verdict === "forged" ? "bad" : "ok"}">防伪签名${r.verdict === "forged" ? "无效" : "有效"}</span>`,
    ].join("");

    $("#verifyResult").className = "card result-card " + cls;
    $("#verifyResult").innerHTML = `
      <div class="vr-head">
        <div class="vr-icon">${icons[r.verdict] || "•"}</div>
        <div>
          <div class="vr-title">${r.verdictLabel || "验真完成"}</div>
          <div class="vr-msg">${r.message || ""}</div>
        </div>
      </div>
      <div class="vr-badges">${badges}</div>
      <h4 style="margin:6px 4px 2px">📋 隐写元数据（本机提取）</h4>
      <div class="meta-table vr-meta">${rows}</div>
      <div class="gen-status" style="text-align:left;color:var(--text-2)">
        🔒 图片本体未上传，仅元数据与 <b>${r.dbRecord ? "服务端登记记录" : "服务端签名校验"}</b> 比对。<br>
        验真时间：${r.verifiedAt || new Date().toISOString()}
      </div>`;
  }

  // ================= 初始化 =================
  window.addEventListener("beforeunload", stopCamera);
})();
