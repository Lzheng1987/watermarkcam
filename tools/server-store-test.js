// 服务端相册模式（storage.mode = server）端到端回归测试
// 覆盖：/api/config 存储模式 → /api/sign 签名 → LSB 隐写 → /api/photos/store 保存
//      → 静态资源访问 → /api/photos 列表 → /api/verify 图像级验真 → DELETE 清理
//
// 用法（需先确认服务端 storage.mode = server 且已重启）：
//   NODE_TLS_REJECT_UNAUTHORIZED=0 node tools/server-store-test.js
process.env.NODE_TLS_REJECT_UNAUTHORIZED = "0";

const zlib = require("zlib");
const BASE = process.env.BASE || "https://localhost:10002";

// ---------- 最小 PNG 编码（RGBA，filter 0） ----------
function crc32(buf) {
  const table = new Int32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    table[n] = c;
  }
  let c = -1;
  for (let i = 0; i < buf.length; i++) c = table[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
  return (c ^ -1) >>> 0;
}
function chunk(type, data) {
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length, 0);
  const td = Buffer.concat([Buffer.from(type, "ascii"), data]);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(td), 0);
  return Buffer.concat([len, td, crc]);
}
function encodePNG(w, h, rgba) {
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(w, 0);
  ihdr.writeUInt32BE(h, 4);
  ihdr[8] = 8; ihdr[9] = 6; // 8bit RGBA
  const stride = w * 4 + 1;
  const raw = Buffer.alloc(stride * h);
  for (let y = 0; y < h; y++) {
    Buffer.from(rgba.buffer, rgba.byteOffset + y * w * 4, w * 4).copy(raw, y * stride + 1);
  }
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk("IHDR", ihdr),
    chunk("IDAT", zlib.deflateSync(raw)),
    chunk("IEND", Buffer.alloc(0)),
  ]);
}

// ---------- LSB 隐写（与前端 web/app.js 同实现） ----------
function buildPayload(dataBytes) {
  const sum = require("crypto").createHash("sha256").update(dataBytes).digest();
  const p = new Uint8Array(9 + dataBytes.length + 32);
  p.set([0x57, 0x4d, 0x31, 0x00], 0);
  p[4] = 1;
  p[5] = (dataBytes.length >> 24) & 0xff;
  p[6] = (dataBytes.length >> 16) & 0xff;
  p[7] = (dataBytes.length >> 8) & 0xff;
  p[8] = dataBytes.length & 0xff;
  p.set(dataBytes, 9);
  p.set(sum, 9 + dataBytes.length);
  return p;
}
function embedLSB(px, payload) {
  const bits = [];
  for (const b of payload) for (let j = 7; j >= 0; j--) bits.push((b >> j) & 1);
  let k = 0;
  for (let i = 0; i < px.length && k < bits.length; i += 4) {
    for (let c = 0; c < 3 && k < bits.length; c++, k++) {
      px[i + c] = bits[k] ? px[i + c] | 1 : px[i + c] & 0xfe;
    }
  }
  return k >= bits.length;
}

async function api(path, opts = {}) {
  const res = await fetch(BASE + path, opts);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
  return data;
}

const W = 400, H = 300;
const sha256 = (buf) => require("crypto").createHash("sha256").update(buf).digest("hex");

(async () => {
  let pass = 0, fail = 0;
  const check = (name, ok, extra = "") => {
    console.log(`${ok ? "✔" : "✘"} ${name}${extra ? " → " + extra : ""}`);
    ok ? pass++ : fail++;
  };

  // 1. 存储模式必须是 server
  const cfg = await api("/api/config");
  check("存储模式为 server", cfg.storage && cfg.storage.mode === "server", cfg.storage?.readable);

  // 2. 构造图片 + 元数据，申请服务端签名
  const px = new Uint8Array(W * H * 4);
  for (let i = 0; i < px.length; i++) px[i] = (i * 7 + 30) % 256;
  for (let i = 3; i < px.length; i += 4) px[i] = 255;
  const id = "svst" + Date.now().toString(36);
  const meta = {
    app: "水印相机", version: "1.0.1", photoId: id,
    shotAt: "2026-10-09 15:00:00", latitude: 22.543096, longitude: 114.057865,
    location: "广东省深圳市福田区", device: "Windows · Chrome", customText: "服务端相册回归测试",
    width: W, height: H, createdAt: new Date().toISOString(),
  };
  const { sig } = await api("/api/sign", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ meta }),
  });
  check("服务端签发防伪签名", !!sig, (sig || "").slice(0, 16) + "…");
  meta.sig = sig;

  // 3. 嵌入隐写 → PNG
  const ok = embedLSB(px, buildPayload(Buffer.from(JSON.stringify(meta))));
  check("LSB 隐写嵌入", ok);
  const png = encodePNG(W, H, px);

  // 4. 上传服务端相册
  const fd = new FormData();
  fd.append("file", new Blob([png], { type: "image/png" }), id + ".png");
  fd.append("meta", JSON.stringify(meta));
  const stored = await api("/api/photos/store", { method: "POST", body: fd });
  check("上传到服务端相册", stored.ok === true, stored.photo?.fileName);
  check("服务端生成缩略图", !!stored.thumbUrl, stored.thumbUrl);

  // 5. 静态资源可访问
  for (const u of [stored.url, stored.thumbUrl]) {
    const r = await fetch(BASE + u);
    check(`静态资源可访问 ${u.split("/").pop()}`, r.ok, `${r.status} ${Math.round((await r.arrayBuffer()).byteLength / 1024)}KB`);
  }

  // 6. 相册列表包含该照片
  const list = await api("/api/photos?page=1&pageSize=100");
  const hit = (list.items || []).find((p) => p.id === id);
  check("相册列表包含该照片", !!hit, `共 ${list.total} 条`);
  let dbMeta = null;
  try { dbMeta = JSON.parse(hit.stegoData); } catch (e) {}
  check("stegoData 可解析且文字一致", dbMeta && dbMeta.customText === meta.customText);

  // 7. 下载服务端保存后的原图，做图像级验真（验证 PNG 重编码未破坏隐写）
  const savedBuf = Buffer.from(await (await fetch(BASE + stored.url)).arrayBuffer());
  check("服务端保存文件哈希与记录一致", sha256(savedBuf) === stored.photo.sha256,
    sha256(savedBuf).slice(0, 16) + "…");

  const vfd = new FormData();
  vfd.append("file", new Blob([savedBuf], { type: "image/png" }), "v.png");
  const vr = await api("/api/verify", { method: "POST", body: vfd });
  check("服务端照片验真通过", vr.verdict === "genuine", `${vr.verdictLabel} · hashMatch=${vr.hashMatch} · metaConsistent=${vr.metaConsistent}`);
  check("元数据比对一致", vr.metaConsistent === true);
  check("图像哈希精确匹配", vr.hashMatch === true);
  check("有数据库登记记录", !!vr.dbRecord);

  // 8. 删除清理
  const del = await api(`/api/photos/${id}`, { method: "DELETE" });
  check("删除照片", del.ok === true);
  const after = await fetch(BASE + stored.url);
  check("删除后文件不可访问", after.status === 404, String(after.status));

  console.log(`\n服务端相册回归：${pass} 项通过，${fail} 项失败`);
  process.exit(fail ? 1 : 0);
})().catch((e) => {
  console.error("测试异常：", e.message);
  process.exit(1);
});
