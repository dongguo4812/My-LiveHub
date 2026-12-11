const base = (process.env.MV_API_BASE_URL || "http://127.0.0.1:3333").replace(/\/+$/, "");
const timeoutMs = Number(process.env.MV_API_TIMEOUT_MS || 20000);
const keyword = process.env.MV_API_KEYWORD || "周杰伦";
const reports = [];
const query = (path, params = {}) => {
  const url = new URL(path, base);
  for (const [key, value] of Object.entries(params)) if (value !== undefined && value !== "") url.searchParams.set(key, String(value));
  return url;
};
async function request(name, path, params = {}, options = {}) {
  const url = query(path, params);
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  try {
    const response = await fetch(url, { signal: controller.signal, headers: process.env.MV_API_COOKIE ? { cookie: process.env.MV_API_COOKIE } : {} });
    const text = await response.text();
    let body;
    try { body = JSON.parse(text); } catch { throw new Error("响应不是 JSON: " + text.slice(0, 180)); }
    if (!response.ok) throw new Error("HTTP " + response.status);
    if (typeof body.code === "number" && body.code !== 200) {
      if (options.allowLogin && [301, 302, 401].includes(body.code)) {
        reports.push({ name, status: "AUTH_REQUIRED", code: body.code });
        return body;
      }
      throw new Error("API code=" + body.code + " " + (body.msg || body.message || ""));
    }
    if (options.allowEmpty !== true && body.code === 200 && isEmptyPayload(body)) throw new Error("返回成功但数据为空");
    reports.push({ name, status: "PASS", code: body.code ?? "missing" });
    return body;
  } catch (error) {
    reports.push({ name, status: "FAIL", error: error.name === "AbortError" ? "请求超时" : error.message });
    if (options.optional) return null;
    throw error;
  } finally { clearTimeout(timer); }
}
function findPlayableUrl(body) {
  const item = findObject(body, x => typeof x.url === "string" && /^https?:\/\//i.test(x.url));
  return item?.url || "";
}
async function probePlaybackUrl(name, url) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), timeoutMs);
  try {
    const response = await fetch(url, { headers: { Range: "bytes=0-1023" }, signal: controller.signal });
    const contentType = response.headers.get("content-type") || "unknown";
    await response.body?.cancel();
    if (!response.ok) throw new Error("媒体服务器 HTTP " + response.status);
    if (!contentType.startsWith("video/") && !contentType.includes("octet-stream")) throw new Error("媒体响应类型异常: " + contentType);
    reports.push({ name, status: "PASS", http: response.status, contentType });
  } catch (error) {
    reports.push({ name, status: "FAIL", error: error.name === "AbortError" ? "媒体地址探测超时" : error.message });
  } finally { clearTimeout(timer); }
}
function isEmptyPayload(body) {
  const keys = ["data", "result", "mvs", "videos", "hotComments", "comments", "subCount"];
  const values = keys.filter(k => k in body).map(k => body[k]);
  if (!values.length) return false;
  return values.every(v => v == null || (Array.isArray(v) && v.length === 0) || (typeof v === "object" && !Array.isArray(v) && Object.keys(v).length === 0));
}
function findObject(value, predicate, seen = new Set()) {
  if (!value || typeof value !== "object" || seen.has(value)) return null;
  seen.add(value);
  if (!Array.isArray(value) && predicate(value)) return value;
  for (const child of Array.isArray(value) ? value : Object.values(value)) {
    const found = findObject(child, predicate, seen);
    if (found) return found;
  }
  return null;
}
function findMvId(body) {
  const obj = findObject(body, x => (x.id != null || x.mvid != null) && (x.name || x.title || x.artist || x.artists));
  const id = obj?.id ?? obj?.mvid;
  return id == null ? "" : String(id);
}
function findArtistId(body) {
  const obj = findObject(body, x => x.artist && typeof x.artist === "object" && x.artist.id != null);
  if (obj) return String(obj.artist.id);
  const artist = findObject(body, x => x.artistId != null);
  return artist ? String(artist.artistId) : "";
}
async function main() {
  const search = await request("MV搜索（search type=1004）", "/search", { keywords: keyword, type: 1004, limit: 10, offset: 0 });
  let mvId = findMvId(search);
  let artistId = findArtistId(search);

  const listTests = [
    ["全部MV列表", "/mv/all", { area: "全部", type: "全部", order: "上升最快", limit: 10, offset: 0 }],
    ["最新MV", "/mv/first", { area: "内地", limit: 10 }],
    ["网易出品MV推荐", "/mv/exclusive/rcmd", { limit: 10, offset: 0 }],
    ["个性化MV推荐", "/personalized/mv", { limit: 10, offset: 0 }],
    ["MV排行榜", "/top/mv", { area: "内地", limit: 10, offset: 0 }],
  ];
  for (const [name, path, params] of listTests) {
    const body = await request(name, path, params, { optional: true });
    if (!mvId && body) mvId = findMvId(body);
    if (!artistId && body) artistId = findArtistId(body);
  }
  if (!mvId) throw new Error("搜索和列表接口均未返回可用于详情/播放测试的 MV ID");
  if (!artistId) {
    const detail = await request("MV详情（获取歌手ID）", "/mv/detail", { mvid: mvId });
    artistId = findArtistId(detail);
  } else {
    await request("MV详情", "/mv/detail", { mvid: mvId });
  }

  const defaultUrl = await request("MV播放地址（默认清晰度）", "/mv/url", { id: mvId });
  if (defaultUrl && !findPlayableUrl(defaultUrl)) throw new Error("默认清晰度接口未返回可用 HTTP(S) 播放地址");
  if (defaultUrl) await probePlaybackUrl("默认清晰度媒体Range探测", findPlayableUrl(defaultUrl));
  const url720 = await request("MV播放地址（720P）", "/mv/url", { id: mvId, r: 720 });
  if (url720 && !findPlayableUrl(url720)) throw new Error("720P 接口未返回可用 HTTP(S) 播放地址");
  if (url720) await probePlaybackUrl("720P媒体Range探测", findPlayableUrl(url720));
  await request("MV互动统计", "/mv/detail/info", { mvid: mvId }, { allowEmpty: true });
  await request("MV评论", "/comment/mv", { id: mvId, limit: 10, offset: 0 }, { allowEmpty: true });
  await request("相似MV", "/simi/mv", { mvid: mvId }, { allowEmpty: true });
  if (artistId) await request("歌手MV列表", "/artist/mv", { id: artistId, limit: 10, offset: 0 }, { allowEmpty: true });
  else reports.push({ name: "歌手MV列表", status: "SKIP", reason: "响应中未提取到 artistId" });

  await request("已收藏MV列表（需登录态）", "/mv/sublist", { limit: 10, offset: 0 }, { allowLogin: true, allowEmpty: true });

  // /mv/sub 会改变账号收藏状态；自动化测试不对真实账号执行收藏/取消收藏。
  reports.push({ name: "收藏/取消收藏MV（/mv/sub）", status: "SKIP", reason: "会修改账号收藏状态，需用户明确授权后单独测试" });

  console.log(JSON.stringify({ base, mvId, artistId: artistId || null, reports }, null, 2));
  const failed = reports.filter(x => x.status === "FAIL");
  if (failed.length) process.exitCode = 1;
}
main().catch(error => { console.error(error.stack || error); process.exitCode = 1; });
