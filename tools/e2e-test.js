// 端到端测试：模拟前端流程（签名 → 隐写 → 提取 → 元数据验真）
// 直接调用服务端 HTTP API（HTTP 10001 / HTTPS 10002）
const crypto = require("crypto");
const https = require("https");

const BASE = "https://localhost:10002";
const agent = new https.Agent({ rejectUnauthorized: false });

function api(path, body) {
  return new Promise((resolve, reject) => {
    const data = JSON.stringify(body || {});
    const req = https.request(BASE + path, {
      method: "POST",
      agent,
      headers: { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(data) },
    }, (res) => {
      let buf = "";
      res.on("data", (c) => (buf += c));
      res.on("end", () => resolve(JSON.parse(buf || "{}")));
    });
    req.on("error", reject);
    req.write(data);
    req.end();
  });
}

// ---- 前端 LSB 实现（同 web/app.js） ----
function toBits(bytes) {
  const bits = new Uint8Array(bytes.length * 8);
  let k = 0;
  for (let i = 0; i < bytes.length; i++) for (let j = 7; j >= 0; j--) bits[k++] = (bytes[i] >> j) & 1;
  return bits;
}
function fromBits(bits, nBytes) {
  const out = new Uint8Array(nBytes);
  for (let i = 0; i < nBytes; i++) { let b = 0; for (let j = 0; j < 8; j++) b = (b << 1) | bits[i * 8 + j]; out[i] = b; }
  return out;
}
function buildStegoPayload(dataBytes) {
  const sum = crypto.createHash("sha256").update(dataBytes).digest();
  const payload = new Uint8Array(9 + dataBytes.length + 32);
  payload.set([0x57, 0x4d, 0x31, 0x00], 0);
  payload[4] = 1;
  payload[5] = (dataBytes.length >> 24) & 0xff; payload[6] = (dataBytes.length >> 16) & 0xff;
  payload[7] = (dataBytes.length >> 8) & 0xff; payload[8] = dataBytes.length & 0xff;
  payload.set(dataBytes, 9); payload.set(sum, 9 + dataBytes.length);
  return payload;
}
function embedLSB(imgData, payload) {
  const bits = toBits(payload);
  let idx = 0;
  for (let i = 0; i < imgData.length && idx < bits.length; i += 4) {
    for (let c = 0; c < 3 && idx < bits.length; c++, idx++) {
      const p = i + c;
      imgData[p] = bits[idx] ? (imgData[p] | 1) : (imgData[p] & 0xfe);
    }
  }
  return idx >= bits.length;
}
function extractLSB(imgData) {
  const bits = new Uint8Array(Math.floor(imgData.length / 4) * 3);
  let k = 0;
  for (let i = 0; i < imgData.length; i += 4) for (let c = 0; c < 3; c++) bits[k++] = imgData[i + c] & 1;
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
  const sum = crypto.createHash("sha256").update(data).digest();
  if (Buffer.from(sum).toString("hex") !== Buffer.from(expect).toString("hex")) throw new Error("校验失败");
  return data;
}

(async () => {
  // 1. 构造 meta → 签名
  const meta = {
    app: "水印相机", version: "1.0.1",
    photoId: "e2e-" + Date.now(),
    shotAt: "2026-08-19 16:30:00",
    latitude: 22.543096, longitude: 114.057865,
    location: "",
    customText: "工程验收 · 2026\n施工单位：XX 建设集团",
    device: "Node E2E",
    sha256: crypto.createHash("sha256").update("fake-png").digest("hex"),
    width: 1280, height: 720,
    createdAt: new Date().toISOString(),
  };
  const { sig } = await api("/api/sign", { meta });
  console.log("1. /api/sign  → sig =", sig.slice(0, 16) + "...");
  meta.sig = sig;

  // 2. 本地嵌入 → 提取（模拟前端）
  const imgData = new Uint8ClampedArray(200 * 200 * 4);
  for (let i = 0; i < imgData.length; i++) imgData[i] = (i * 13 + 7) % 256;
  embedLSB(imgData, buildStegoPayload(Buffer.from(JSON.stringify(meta))));
  const extracted = extractLSB(imgData);
  const meta2 = JSON.parse(Buffer.from(extracted).toString("utf-8"));
  console.log("2. 前端嵌入→提取往返 =", JSON.stringify(meta2) === JSON.stringify(meta) ? "一致 ✓" : "不一致 ✗");

  // 3. 登记元数据
  const reg = await api("/api/register", { meta });
  console.log("3. /api/register →", reg.ok ? "ok ✓" : "失败 ✗", JSON.stringify(reg));

  // 4. 验真（正确 meta）
  const v1 = await api("/api/verify-meta", { meta });
  console.log("4. /api/verify-meta(原始) →", v1.verdict, "|", v1.verdictLabel, "| metaConsistent =", v1.metaConsistent);

  // 5. 验真（篡改字段 → 签名失效）
  const tampered = { ...meta, shotAt: "2020-01-01 00:00:00" };
  const v2 = await api("/api/verify-meta", { meta: tampered });
  console.log("5. /api/verify-meta(篡改时间) →", v2.verdict, "|", v2.verdictLabel);

  // 5b. 验真（篡改自定义水印文字 → 签名失效，验证 customText 参与签名）
  const tamperedText = { ...meta, customText: "伪造的水印文字" };
  const v2b = await api("/api/verify-meta", { meta: tamperedText });
  console.log("5b. /api/verify-meta(篡改水印文字) →", v2b.verdict, "|", v2b.verdictLabel);

  // 6. 验真（未登记 id，签名有效）
  const noReg = { ...meta, photoId: "e2e-noreg-" + Date.now() };
  const { sig: sig2 } = await api("/api/sign", { meta: noReg });
  noReg.sig = sig2;
  const v3 = await api("/api/verify-meta", { meta: noReg });
  console.log("6. /api/verify-meta(未登记) →", v3.verdict, "|", v3.verdictLabel);

  // 7. 地址 / 天气字段纳入签名（v1.6）
  const withExt = {
    ...meta,
    photoId: "e2e-ext-" + Date.now(),
    location: "广东省深圳市南山区科技园",
    weather: "晴 28℃",
  };
  const { sig: sig3 } = await api("/api/sign", { meta: withExt });
  withExt.sig = sig3;
  await api("/api/register", { meta: withExt });
  const v4 = await api("/api/verify-meta", { meta: withExt });
  console.log("7. /api/verify-meta(含地址+天气) →", v4.verdict, "| metaConsistent =", v4.metaConsistent);

  // 7b. 篡改天气 → 签名失效
  const tamperedWeather = { ...withExt, weather: "暴雨 10℃" };
  const v5 = await api("/api/verify-meta", { meta: tamperedWeather });
  console.log("7b. /api/verify-meta(篡改天气) →", v5.verdict, "|", v5.verdictLabel);

  // 7c. 旧照片（无 weather 字段）仍可验真 → 向后兼容
  const legacy = { ...meta, photoId: "e2e-legacy-" + Date.now() };
  delete legacy.weather;
  const { sig: sig4 } = await api("/api/sign", { meta: legacy });
  legacy.sig = sig4;
  const v6 = await api("/api/verify-meta", { meta: legacy });
  console.log("7c. /api/verify-meta(旧版无天气字段) →", v6.verdict, "|", v6.verdictLabel);

  const pass = v1.verdict === "genuine" && v1.metaConsistent === true &&
    v2.verdict === "forged" && v2b.verdict === "forged" && v3.verdict === "genuine" &&
    v4.verdict === "genuine" && v5.verdict === "forged" && v6.verdict === "genuine";
  console.log("\n端到端结果:", pass ? "全部通过 ✅" : "存在失败 ❌");
})().catch((e) => { console.error("E2E 异常:", e.message); process.exit(1); });
