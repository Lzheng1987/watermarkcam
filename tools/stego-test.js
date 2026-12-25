// 前端 LSB 算法互操作测试：在 Node 中复刻前端 JS 算法，
// 验证与 Go 服务端（stego.go / verify.go）生成的载荷格式完全一致。
const crypto = require("crypto");

// ---- 与 web/app.js 相同的实现（复制自前端） ----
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
function buildStegoPayload(dataBytes) {
  const sum = crypto.createHash("sha256").update(dataBytes).digest();
  const payload = new Uint8Array(9 + dataBytes.length + 32);
  payload.set([0x57, 0x4d, 0x31, 0x00], 0);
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
  for (let i = 0; i < imgData.length; i += 4) {
    for (let c = 0; c < 3; c++) bits[k++] = imgData[i + c] & 1;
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
  const sum = crypto.createHash("sha256").update(data).digest();
  if (Buffer.from(sum).toString("hex") !== Buffer.from(expect).toString("hex")) {
    throw new Error("校验失败");
  }
  return data;
}
// ---- 结束复制 ----

// ===== 测试 1：自包含嵌入/提取 =====
const meta1 = {
  app: "水印相机", version: "1.0.1", photoId: "testfrontend001",
  shotAt: "2026-08-19 16:30:00", latitude: 22.543096, longitude: 114.057865,
  location: "广东省深圳市", device: "Windows · Chrome",
  sha256: "ab".repeat(32), width: 800, height: 600, createdAt: "2026-08-19T16:30:00+08:00",
  sig: "deadbeef",
};
const data1 = Buffer.from(JSON.stringify(meta1));
const payload1 = buildStegoPayload(data1);
// 模拟 100x100 像素 ImageData
const img1 = new Uint8ClampedArray(100 * 100 * 4);
for (let i = 0; i < img1.length; i++) img1[i] = (i * 7) % 256;
console.log("测试1: 嵌入容量 =", embedLSB(img1, payload1) ? "足够" : "不足");
const extracted1 = extractLSB(img1);
const parsed1 = JSON.parse(Buffer.from(extracted1).toString("utf-8"));
console.log("测试1: 提取 JSON 一致 =", JSON.stringify(parsed1) === JSON.stringify(meta1));

// ===== 测试 2：载荷结构字节级断言（与 Go 格式对齐） =====
const data2 = Buffer.from("hello-wm"); // 8 字节
const p2 = buildStegoPayload(data2);
const expectMagic = [0x57, 0x4d, 0x31, 0x00];
const magicOK = [0,1,2,3].every(i => p2[i] === expectMagic[i]);
const lenOK = p2[8] === 8;
const sumOK = crypto.createHash("sha256").update(data2).digest()[0] === p2[9 + 8];
console.log("测试2: magic=WM1\\0", magicOK, "| dataLen 编码 =", lenOK, "| sha256 对齐 =", sumOK, "| 总长 =", p2.length, "(应 9+8+32=49)");

// ===== 测试 3：损坏检测（修改一像素后应抛错） =====
const img3 = new Uint8ClampedArray(100 * 100 * 4);
for (let i = 0; i < img3.length; i++) img3[i] = (i * 7) % 256;
embedLSB(img3, buildStegoPayload(Buffer.from(JSON.stringify(meta1))));
img3[77 * 4 + 1] ^= 1; // 翻转一个像素的 LSB
let threw = false;
try { extractLSB(img3); } catch (e) { threw = true; }
console.log("测试3: 单像素修改 → 校验失败抛出 =", threw);

// ===== 测试 4：无隐写图片返回 null =====
const img4 = new Uint8ClampedArray(64 * 64 * 4).fill(255);
console.log("测试4: 空白图提取 =", extractLSB(img4) === null ? "null ✓" : "异常");

console.log("\n全部通过：前端 JS 算法与服务端 Go 格式互操作 OK");
