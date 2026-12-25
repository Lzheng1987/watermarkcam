// 产品 PPT 截图脚本：用无头 Chrome 依次截取拍摄页 / 相机预览 / 相册 / 批量操作 / 验真页
// 运行（在项目根目录）：
//   NODE_PATH=C:/Users/zz/.workbuddy/binaries/node/workspace/node_modules node tools/take-screenshots.js
const path = require("path");
const fs = require("fs");
const { chromium } = require("playwright-core");

const ROOT = path.resolve(__dirname, "..");
const OUT = path.join(ROOT, "水印相机产品介绍", "assets");
const BASE = "https://localhost:10002";

const DEMO_PHOTOS = [
  // 服务端 /api/upload 生成的成品图（含隐写与签名）
  { file: "b483bedda8990ce3930b6bd0279fb38e.png", shotAt: "2026-10-10 09:42:17", customText: "工程验收 · 3号楼外墙抹灰" },
  { file: "7ae9d474901579690fc36391e5dd36bf.png", shotAt: "2026-10-10 14:05:33", customText: "外勤打卡 · 设备巡检" },
  { file: "b68248b65e1688d52c00bb787bd694bc.png", shotAt: "2026-10-10 16:20:05", customText: "资产盘点 · 机房B列" },
];

async function injectAlbumPhotos(page) {
  await page.evaluate(async (photos) => {
    const db = await new Promise((res, rej) => {
      const r = indexedDB.open("watermarkcam", 1);
      r.onupgradeneeded = () => {
        const d = r.result;
        if (!d.objectStoreNames.contains("photos")) {
          const st = d.createObjectStore("photos", { keyPath: "id" });
          st.createIndex("createdAt", "createdAt");
        }
      };
      r.onsuccess = () => res(r.result);
      r.onerror = () => rej(r.error);
    });
    for (let i = 0; i < photos.length; i++) {
      const p = photos[i];
      const blob = await (await fetch("/assets/photos/" + p.file)).blob();
      const rec = {
        id: "demo" + i + "0123456789abcdef0123456789abcdef",
        blob,
        shotAt: p.shotAt,
        latitude: 22.543096,
        longitude: 114.057865,
        device: "Android · Chrome",
        width: 800,
        height: 600,
        sha256: "",
        meta: {
          app: "水印相机", version: "1.0.1", photoId: "demo" + i,
          shotAt: p.shotAt, latitude: 22.543096, longitude: 114.057865,
          location: "广东省深圳市福田区莲花街道", customText: p.customText,
          weather: "晴 30℃", device: "Android · Chrome",
          sha256: "", width: 800, height: 600,
          createdAt: new Date().toISOString(), sig: "3f9a…（演示数据）",
        },
        createdAt: new Date(Date.now() - i * 3600e3).toISOString(),
      };
      await new Promise((res, rej) => {
        const tx = db.transaction("photos", "readwrite");
        tx.objectStore("photos").put(rec);
        tx.oncomplete = () => res();
        tx.onerror = () => rej(tx.error);
      });
    }
  }, DEMO_PHOTOS);
}

(async () => {
  fs.mkdirSync(OUT, { recursive: true });
  const browser = await chromium.launch({
    channel: "chrome",
    headless: true,
    args: [
      "--use-fake-ui-for-media-stream",
      "--use-fake-device-for-media-stream",
      "--ignore-certificate-errors",
    ],
  });
  const context = await browser.newContext({
    ignoreHTTPSErrors: true,
    viewport: { width: 1440, height: 900 },
    deviceScaleFactor: 2, // 高清截图，PPT 里更清晰
    permissions: ["geolocation"],
    geolocation: { latitude: 22.543096, longitude: 114.057865 },
  });
  const page = await context.newPage();
  await page.goto(BASE, { waitUntil: "networkidle" });
  // 悬浮顶栏在元素截图拼接时会遮挡画面，临时改为普通布局
  await page.evaluate(() => {
    const tb = document.querySelector(".topbar");
    if (tb) tb.style.position = "static";
  });

  const shoot = page.locator("#page-shoot");
  const album = page.locator("#page-album");
  const verifyPage = page.locator("#page-verify");
  const shot = (loc, name) => loc.screenshot({ path: path.join(OUT, name) });

  // ---- 1. 拍摄页：设置面板展开（含定位/地址/天气/自定义文字） ----
  await page.click("#btnToggleSettings");
  await page.fill("#inpCustom", "工程验收 · 深圳安联大厦项目");
  // 开关 input 视觉隐藏（switch 样式），直接派发事件更稳
  await page.evaluate(() => {
    for (const id of ["optAddr", "optWeather"]) {
      const el = document.getElementById(id);
      if (el && !el.checked) {
        el.checked = true;
        el.dispatchEvent(new Event("change"));
      }
    }
  });  await page.click("#btnLocate");
  await page.waitForTimeout(4500); // 等地址与天气解析
  await shot(shoot, "ui-shoot-settings.png");
  console.log("✔ ui-shoot-settings.png");

  // ---- 2. 相机预览 + 水印实时叠加（无头假摄像头画面） ----
  await page.click("#btnStartCamera");
  await page.waitForTimeout(2500);
  await page.click("#btnToggleSettings"); // 收起设置面板，聚焦预览
  await page.waitForTimeout(800);
  await shot(shoot, "ui-shoot-camera.png");
  console.log("✔ ui-shoot-camera.png");
  await page.click("#btnToggleSettings"); // 重新展开，供下一步状态
  await page.evaluate(() => window.stopCamera && window.stopCamera());
  // 直接切 tab（切出拍摄页会自动关相机）

  // ---- 3. 相册页：注入演示照片 ----
  await injectAlbumPhotos(page);
  await page.click('.tab[data-tab="album"]');
  await page.waitForTimeout(1200);
  await shot(album, "ui-album.png");
  console.log("✔ ui-album.png");

  // ---- 4. 批量选择模式 ----
  await page.click("#btnBatch");
  await page.waitForTimeout(300);
  const boxes = page.locator(".sel-check");
  const n = await boxes.count();
  for (let i = 0; i < Math.min(2, n); i++) {
    await boxes.nth(i).click();
  }
  await page.waitForTimeout(300);
  await shot(album, "ui-album-batch.png");
  console.log("✔ ui-album-batch.png");

  // ---- 5. 验真页：上传服务端生成的隐写原图，得到"原始真品"报告 ----
  await page.click('.tab[data-tab="verify"]');
  await page.setInputFiles("#verifyInput", path.join(ROOT, "assets", "photos", DEMO_PHOTOS[0].file));
  await page.waitForTimeout(3000);
  await shot(verifyPage, "ui-verify.png");
  console.log("✔ ui-verify.png");

  await browser.close();
  console.log("全部截图完成 →", OUT);
})().catch((e) => {
  console.error("截图失败：", e);
  process.exit(1);
});
