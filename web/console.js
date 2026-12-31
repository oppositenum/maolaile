"use strict";

const entry = document.getElementById("entry");
const login = document.getElementById("owner-login");
const loginButton = login.querySelector("button");
const loginStatus = document.getElementById("entry-status");
const template = document.getElementById("console-template");
let session = null;
let checking = 0;
let authenticating = false;
let syncQueued = false;

// Announce invalidation only. Each tab checks the cookie with the server.
const channel = typeof BroadcastChannel === "function" ? new BroadcastChannel("maolaile-session") : null;
function announce() {
  if (channel) channel.postMessage("changed");
  else {
    try { localStorage.setItem("maolaile-session", String(Date.now())); } catch { /* focus also rechecks */ }
  }
}

function showLogin(message, error = false) {
  checking++;
  if (session) {
    session.controller.abort();
    session.root.remove();
    login.reset();
    session = null;
  }
  entry.hidden = false;
  loginStatus.textContent = message;
  loginStatus.classList.toggle("error", error);
  loginButton.disabled = authenticating;
}

function enter(data) {
  if (!data?.owner?.id) throw new Error("invalid owner");
  const owner = {id: String(data.owner.id), name: data.owner.name};
  if (session?.owner.id === owner.id) return;
  showLogin("");
  login.reset();
  entry.hidden = true;
  const root = document.createElement("div");
  root.className = "console-root";
  root.append(template.content.cloneNode(true));
  document.body.append(root);
  session = {owner, root, controller: new AbortController()};
  mountConsole(session);
}

// Avoid showing provider errors, which may contain credential-bearing URLs.
async function request(path, method = "GET", payload, context) {
  if (context && context !== session) throw new Error("stale");
  const headers = payload ? {"Content-Type": "application/json"} : {};
  if (context) headers["X-Owner-ID"] = context.owner.id;
  const response = await fetch(path, {
    method, cache: "no-store", redirect: "error", credentials: "same-origin",
    signal: context?.controller.signal, headers,
    body: payload ? JSON.stringify(payload) : undefined,
  });
  if (context && context !== session) throw new Error("stale");
  if (response.status === 401 && context) {
    showLogin("登录已失效或主账号已切换，请重新登录。");
  }
  if (!response.ok) {
    const err = new Error(String(response.status));
    if (context && method === "POST" && /\/actions\//.test(path) && response.status === 409) {
      const problem = await response.json().catch(() => null);
      if (typeof problem?.error === "string") err.actionReason = problem.error;
    }
    throw err;
  }
  if (path === "/api/logout") return;
  const data = await response.json();
  if (context && context !== session) throw new Error("stale");
  return data;
}

async function checkSession() {
  if (authenticating) {
    syncQueued = true;
    return;
  }
  const version = ++checking;
  try {
    const data = await request("/api/session");
    if (version === checking) enter(data);
  } catch (err) {
    if (version !== checking) return;
    if (err.message === "401") showLogin(session ? "登录已失效，请重新登录。" : "");
    else showLogin("无法确认登录状态，请检查网络后重试。", true);
  }
}

function sessionChanged() {
  if (!authenticating) showLogin("正在更新登录状态…");
  checkSession();
}

function finishAuth() {
  authenticating = false;
  loginButton.disabled = false;
  if (syncQueued) {
    syncQueued = false;
    checkSession();
  }
}

login.onsubmit = async event => {
  event.preventDefault();
  if (session || authenticating || loginButton.disabled) return;
  const account = login.elements.account.value.trim();
  if (!account) return showLogin("请输入手机号或 ID。", true);
  const password = login.elements.password.value;
  login.elements.password.value = "";
  authenticating = true;
  showLogin("正在登录…");
  try {
    const data = await request("/api/login", "POST", {account, password});
    enter(data);
    announce();
  } catch (err) {
    if (err.message === "409") {
      showLogin("该子账号已归属其他主账号，无法单独登录。请使用所属主账号登录。", true);
      return;
    }
    showLogin(["400", "401", "403"].includes(err.message)
      ? "登录失败，请检查主账号和密码。" : "暂时无法登录，请检查网络或游戏服务后重试。", true);
  } finally {
    finishAuth();
  }
};

if (channel) channel.onmessage = sessionChanged;
window.addEventListener("storage", event => {
  if (event.key === "maolaile-session") sessionChanged();
});
window.addEventListener("focus", checkSession);
window.addEventListener("pageshow", event => { if (event.persisted) sessionChanged(); });
document.addEventListener("visibilitychange", () => { if (!document.hidden) checkSession(); });
checkSession();

function guildKey(account) {
  const id = String(account.family_id || "").trim();
  return id === "0" ? "" : id;
}

function groupAccounts(accounts, ownerId, filter) {
  const groups = new Map();
  for (const account of accounts.values()) {
    if (account.id === ownerId) continue;
    const key = guildKey(account);
    const label = key ? "公会 " + key : "未加入公会";
    const haystack = [account.name, "ID " + account.id, label, "公会" + key].join(" ");
    if (filter && !haystack.toLowerCase().includes(filter)) continue;
    if (!groups.has(key)) groups.set(key, {key, label, members: []});
    groups.get(key).members.push(account);
  }
  const ordered = [...groups.values()].sort((a, b) =>
    Number(!a.key) - Number(!b.key) || a.key.localeCompare(b.key, "zh-CN", {numeric: true}));
  for (const group of ordered) group.members.sort((a, b) => Number(a.id) - Number(b.id));
  return ordered;
}

function mountConsole(context) {
  const {root, owner, controller} = context;
  const {signal} = controller;
  const byId = id => root.querySelector("#" + CSS.escape(id));
  const api = (path, method, payload) => request(path, method, payload, context);

  const workspace = byId("workspace");
  const scope = byId("scope");
  const addForm = byId("add-form");
  const dialog = byId("login-dialog");
  const accounts = new Map();
  const historyById = new Map();
  const pending = new Set();
  const jobs = new Map([
    ["monday-mining","每周进入深海挖矿"],
    ["morning-exchange","早间活动兑换"],
    ["auto-draw","按目标自动转盘"],
    ["auto-dragon","自动打龙与助战"],
    ["auto-pieces","自动好友补片"],
    ["guild-daily", "自动公会日常"],
    ["daily-tasks", "领取每日任务"],
    ["full-daily", "执行完整日常"],
    ["reward-sweep", "补领签到和任务"],
    ["mining-rewards", "领取挖矿奖励"],
    ["auto-mining", "自动挖矿"],
    ["auto-beach", "自动海滩"],
    ["auto-pull", "拉动物"],
    ["auto-steam", "开汤圆"],
    ["auto-wheel", "幸运转盘"],
    ["auto-sign", "公会签到"],
    ["auto-boss-prize", "领取打龙奖励"],
    ["auto-exchange-daily", "日常活动兑换"],
    ["auto-exchange-last", "活动收尾"],
    ["auto-online", "在线检查"],
    ["morning-pull", "早间拉动物"],
    ["auto-shovels", "领取助力铲子"],
    ["reset-rows", "重置拉取行并查询拼图"],
    ["animal-baseline", "记录动物初始数量"],
  ]);
  const schedules = {
    "monday-mining":"周一 06:30 报名并核对分组排名。启动或开启时补查，已有分组不重复报名，未确认排名每 2 小时复查。不使用挖矿道具。",
    "morning-exchange":"每日 06:30 按第 5 至 1 档循环兑换汤圆、圣诞、海滩、小岛和糖果奖励，可能耗尽库存。",
    "auto-draw":"周一至周六 00:05、01:05、03:05、04:05 和 08:05 至 23:45 每 20 分钟检查今日能量消耗，优先公会额度。达标后跳过，未达标只补差额。每轮最多 100 次。按设置可能抽宠、消耗道具、攻击、偷取或助力。",
    "auto-dragon":"中午 12 点或晚间 21、23 点召唤并攻击自己的龙，450 秒后助战，可另选单龙五炮。会消耗召唤石和炮弹。",
    "auto-pieces":"06:05 按设置的供料账号与单号上限补片。可能接收、取消和替换 1 号位求赠，消耗供料好友的多余拼图。",
    "guild-daily": "勾选免费能量后 10:55 先检查该项，11:00 按进度补做。11 点起每小时 44 分复查。普通转盘或完整日常转盘完成后及每日 11:00、14:15、17:00、20:15、22:50、23:50 检查。当天转盘消耗达到门槛后按共用计划执行，可能发言、消耗道具和攻击。请先核对上方勾选项。",
    "daily-tasks": "每天 05:10、10:40、22:40，05 点起每小时 25 分及 23:54 补领奖励和礼盒。同一时段开启完整日常时由完整日常处理",
    "full-daily": "05 点起每小时 25 分及 23:54 补领奖励。每天 05:10、10:40、22:40，非周六自动签到后也执行。每轮每号最多转 100 次，按需攻击、偷取、消耗宠物道具、给名下好友赠 1 片拼图、收矿金，在活动公会消耗金币建造并领取任务奖励",
    "reward-sweep": "每天 01:33、06:33、15:33、23:33 补领签到三档、个人及公会任务，01 点起每小时 49 分及 23:56 复查，不开礼盒，不发聊天",
    "mining-rewards": "立即执行，之后每分钟一次",
    "auto-mining": "立即执行，每分钟一轮，直到无候选，错误后 15 分钟再检查",
    "auto-beach": "启动后错峰执行，之后按海滩进度调度，错误后 15 分钟再检查",
    "auto-pull": "周一至周六 07:00 至 23:30 前，整点和半点执行，开启或重启后等下个时段",
    "auto-steam": "启动后错峰执行，按蒸箱成熟时间检查，最多间隔 31 分 40 秒。开启添柴后会消耗名下好友柴火",
    "auto-wheel": "每天 07:35，转盘额度 100",
    "auto-sign": "开启对应设置时，签到后会转盘、周六会召唤龙并消耗助手炮弹。每小时 18 分和 23:53 核对个人与公会签到及三档奖励，缺项才补，补签不发言、不购买。02:01、03:01 只补缺项。每天 00:01 完整签到，先等本轮账号签到结束，再领取奖励并向公会发送 Hi。按主号设置决定是否升级转盘、购买公会商品和海滩互助",
    "auto-boss-prize": "按打龙模式在 12:05 或 19:05 领奖",
    "auto-exchange-daily": "每天 13:05，允许自动补料时会消耗供料名单中的好友材料。按活动配置使用材料或投掷最多 50 次骰子",
    "auto-exchange-last": "每天 23:10、23:46，按星期和截止时间执行，可能耗尽活动材料、循环领取腊八奖励、合成拼图或领取公会奖励",
    "auto-online": "每小时第 33 分钟检查在线状态",
    "morning-pull": "每天 07:05 拉动物",
    "auto-shovels": "每天 05:05 领取三档助力铲子",
    "reset-rows": "每天 06:00 覆盖当前拉取行设置并查询拼图，公会计划中指定的公会重置为第 1 至 3 行，其他公会重置为第 1 至 6 行",
    "animal-baseline": "每天 06:30，重置当天动物统计",
  };
  const bossGroups = ["newBoss1", "newBoss2", "newBoss3", "cowBoss1", "mmBoss1", "boss3"];
  const actionLabels = new Map(jobs);
  for (const button of workspace.querySelectorAll("[data-action],[data-coop]")) {
    const name = button.dataset.action || button.dataset.coop;
    if (!actionLabels.has(name)) actionLabels.set(name, button.textContent);
  }
  actionLabels.set("attack-own-boss", "打自己的龙");
  actionLabels.set("catch-boxes", "抓宝箱");
  actionLabels.set("mine", "挖矿");
  actionLabels.set("animal-match", "查询公会对战");
  actionLabels.set("auto-reconnect", "区服会话失效 · 自动重连");
  actionLabels.set("mail-preview", "邮件领取预览");
  const detailReports = new Set(["event-status", "boss-status", "scheduled-tasks"]);
  const dailyActions = new Set(["daily-progress", "run-daily", "reward-sweep", "claim-daily-tasks", "family-sign", "sign-rewards"]);
  const readOnly = new Set([...detailReports, "friend-requests", "piece-requests", "guild-sign-status", "guild-daily-status", "draw-reward-status", "daily-progress", "mail-preview", "check-online", "user-info", "friend-boss-cannon", "enemy",
    "mining-status", "mail-status", "beach-status", "piece-status","account-info", "guild-status", "search-rice-cake",
    "family-energy", "family-day-task", "today-animal", "family-report", "animal-board"]);
  let current = "";
  let revision = 0;
  let listVersion = 0;
  let polling = false;

  const accountPath = id => "/api/accounts/" + encodeURIComponent(id);
  const identity = account => (account.name || "未命名") + " · " + account.id;

  const ownerButton = byId("owner-account");
  byId("bind-owner").textContent = identity(owner);
  byId("owner-name").textContent = owner.name || "未命名";
  byId("owner-id").textContent = "ID " + owner.id;
  ownerButton.onclick = () => chooseAccount(owner.id);
  byId("logout").onclick = async () => {
    if (authenticating || signal.aborted) return;
    authenticating = true;
    checking++;
    root.inert = true;
    byId("logout").textContent = "退出中…";
    try {
      await api("/api/logout", "POST");
      showLogin("已退出登录。");
      announce();
    } catch (err) {
      if (!signal.aborted) {
        root.inert = false;
        byId("logout").textContent = "退出登录";
        byId("logout-error").textContent = "未确认退出，请重试。";
      }
    } finally {
      finishAuth();
    }
  };

  function failure(err) {
    const hints = {
      400: "请检查输入参数", 403: "此操作受限", 404: "未找到账号或操作，请刷新",
      409: "操作未完成，请检查账号状态与任务队列", 502: "登录或上游服务异常，请检查账号与连接",
    };
    if (err.actionReason) return safeReason(err.actionReason);
    return hints[err.message] || "未收到有效响应，请核实状态后再操作";
  }

  const fields = {
    applications:"申请人", application_count:"好友申请数", donation_count:"公会求赠数", donation_requests:"求赠明细", companion_count:"宠物数量",
    piece_shortage:"剩余缺口", piece_notes:"补片明细", material_sent:"赠送已受理", material_received:"入库已核实", material_notes:"材料明细",
    requested: "请求次数", error_code: "游戏服返回码",
    matched: "匹配邮件（封）", planned: "预计领取（封）", limited: "受限", max_mails: "每号封数上限",
    estimated_hits: "预计使用次数", group: "组别", gold: "金币", beach_items_182: "铲子", online: "在线", eligible_friends: "可助战好友（至少 9 发）", unknown_friends: "未知库存好友",
    already_active: "目标已被通缉", activity: "活动", needed_gem: "短缺宝石", needed_items: "短缺道具",
    helper: "助力账号", external: "外部助力次数", vip: "VIP 参与数", sugar: "糖果赠送数", dice: "骰子活动赠送数", failed: "失败",

    claimed_today:"今日已领", available_sets:"可拼套数", needed:"缺口", scheduled:"延迟领奖数",
    claimed_energy:"已领能量", estimated_energy:"预计兑换能量", attempts:"尝试次数", accepted_count:"受理次数", full_rows:"已有 4 人的行", rejected_rows:"被拒行", tried_rows:"已尝试行",
    team_counts:"各行人数", own_row:"本人所在行", worker_busy:"工人忙碌",
    id: "账号", name: "昵称", family_id: "公会", pull_rows: "拉取规则", draw_status: "转盘状态",
    has_token: "已有登录记录", has_zone: "已有区服记录", energy: "能量", star: "星星",
    boss_cannon: "炮弹", wheel_times: "转盘次数", flush_times: "刷新时间", animals: "动物",
    signed: "签到", steps: "步骤", cancelled: "已取消", unlocked: "已解锁", pulled: "已拉取",
    food_id: "食物编号", row: "行", foods: "食物数", task_prizes: "任务奖励", gold_chunks: "金块",
    refreshed: "已刷新", hits: "命中", tries: "尝试", quality: "品质", boxes: "宝箱",
    killed: "击杀", spent: "消耗", attacked: "攻击", boss_id: "龙编号", hp: "血量", shots: "轮数",
    used: "已使用", target: "目标", claimed: "已领取", exchanged: "已兑换", index: "编号",
    opened: "已开启", start_time: "开始时间", rolled: "已投掷", helped: "已助力", rounds: "轮数",
    return_gift: "回归礼物", mined: "已挖矿", choice: "选格", score: "分数", reason: "原因", amount: "数量", times: "次数",
    received: "已收到", count: "数量", spins: "转动次数", remaining: "剩余", wait_seconds: "等待秒数",
    sets: "可配套数", limiting_id: "短缺编号", mail_energy: "邮件能量", summon_boss_stone: "召唤石",
    wheel_upgrade_174: "转盘道具", eligible: "可添柴", ready: "已煮好", added: "已添柴", preview: "仅预览",
    completed: "已完成", need_help: "还需助力", next: "下次检查时间",
    draw_limit: "日摇能量设置", day_draw: "日摇", pending: "未完成", available: "待领", inventory: "动物库存", today: "今日变化",
    enemy: "对方估算", enemy_score: "对方估算分数", note: "说明", enemy_id: "对方公会", enemy_name: "对方公会名称", pet_upgrades: "宠物已升级次数", box_help: "好友礼盒助力",
    rank_scores: "挖矿榜", laba: "腊八碗", unavailable: "暂不可用",
    repaired: "修复", upgraded: "升级", common_used: "使用通用碎片", drawn: "转盘次数",
    events_completed: "已完成转盘事件", draw_multi: "实际倍率", energy_after_draw: "剩余能量", share_type: "助力类型",
  };

  const detailLabels = {
    familyDayTask: "公会日常", gold: "金币", familyCoin: "公会币", familyWeekActive: "本周公会活跃",
    createTime: "创建时间", friendCount: "好友数", now: "游戏服时间", totalGold: "累计金币",
    dayDraw: "今日转盘消耗", elevenEnergy: "活动返利能量", dayAttack: "今日攻击", daySteal: "今日偷取",
    dayFriendEnergy: "好友能量", clamp: "夹子", timeMachine: "时光机", monthVipEndTime: "月卡到期",
    wheelLevel: "转盘等级", playLuckyWheelNumDaily: "今日幸运转盘", getPiecePrizeTimes: "今日拼图领奖",
    miningItems: "挖矿道具", animal: "动物", gemList: "宝石", beachItems: "海滩道具",
    wheelUpgradeItem: "转盘道具", buildPrice: "建造价格", count: "进度", prize: "奖励",
  };

  function formatNumbers(values) {
    if (Number.isFinite(values)) return String(values);
    if (!values || typeof values !== "object") return "";
    return Object.entries(values).flatMap(([key, value]) => {
      const name = detailLabels[key] || (/^\d+$/.test(key) ? key : "");
      if (!name) return [];
      const formatted = formatNumbers(value);
      if (!formatted) return [];
      return name + " " + (typeof value === "object" ? "（" + formatted + "）" : formatted);
    }).join("、");
  }

  function summarize(result) {
    const entries = [];
    const awards = result?.draw_rewards || (result?.personal ? result : null);
    if (awards) {
      const personal = awards.personal, guild = awards.guild;
      const details = ["个人任务本次已领 " + personal.claimed + " 项，此前已领 " + personal.already_claimed + " 项"];
      if (personal.available?.length) details.push("个人待领 " + personal.available.join("、"));
      if (personal.pending?.length) details.push("个人未完成 " + personal.pending.join("、"));
      if (awards.rebates?.length) details.push("转盘返利 " + awards.rebates.join("、"));
      if (awards.mine) details.push("矿金 " + awards.mine);
      if (awards.box) details.push("礼盒 " + awards.box);
      if (guild) {
        details.push("公会任务本次已领 " + guild.claimed + " 项，待领 " + (guild.available?.join("、") || "无"));
        if (guild.pending?.length) details.push("公会未完成 " + guild.pending.join("、"));
      }
      for (const note of [...(personal.gift_notes || []), ...(personal.task_errors || []), ...(awards.issues || [])]) details.push(safeReason(note));
      entries.push(details.join("\n"));
    }
    if (result?.guild_daily) {
      const g = result.guild_daily;
      entries.push("自动公会日常领取 " + g.claimed + " 项", ...[...(g.notes || []), ...(g.issues || [])].map(safeReason));
    }
    if (result?.preview && result.kind) {
      const actions = {"claim-mail": "匹配邮件", "claim-energy-mail": "能量邮件", "make-rice-cake": "汤圆原料邮件"};
      entries.push((actions[result.kind] || "邮件") + "预览（本次未领取）\n");
    }
    for (const [key, title] of Object.entries(fields)) {
      if (key === "preview" && result?.preview && result.kind) continue;
      let value = result?.[key];
      if (value === null && ["beach_items_182", "gold", "day_draw", "star", "energy", "mail_energy", "boss_cannon", "summon_boss_stone", "wheel_times"].includes(key)) value = "未返回";
      if (value == null || value === "") continue;
      if (Array.isArray(value)) value = value.join("、") || "无";
      if (typeof value === "object") continue;
      if (key === "next") value = new Date(value).toLocaleString();
      if (typeof value === "boolean") value = value ? "是" : "否";
      entries.push(title + " " + value);
    }
    for (const [key, title] of [["missing","缺少碎片"],["stock","碎片库存"],["remaining_hp","剩余血量"],["redeemed","兑换档位"],["rejected","未兑换档位"]]) {
      const values = result?.[key];
      if (values && typeof values === "object") {
        entries.push("\n" + title + "　" + (Object.entries(values).map(([k,v]) => k + " × " + v).join("、") || "无"));
      }
    }
    for (const [index, group] of bossGroups.entries()) {
      if (result?.[group]) entries.push("第 " + (index + 1) + " 组　" + summarize(result[group]));
    }
    if (result?.details) {
      for (const [key, value] of Object.entries(result.details)) {
        if (!Object.hasOwn(detailLabels, key)) continue;
        const formatted = formatNumbers(value);
        if (formatted) entries.push("\n" + detailLabels[key] + "　" + formatted);
      }
    }
    if (Array.isArray(result?.data)) {
      entries.push("共 " + result.data.length + " 位玩家");
      for (const player of result.data) {
        entries.push("\n" + player.nickname + "　ID " + player.uid + "　" + (player.policeName || "未被通缉"));
      }
    }
    if (result?.bowl) entries.push("\n腊八碗　" + summarize(result.bowl));
    if (Array.isArray(result?.results)) {
      for (const row of result.results) {
        entries.push("\n" + (row.error ? (row.id || row.group || "") + " 执行失败" : summarize(row.result || row)));
      }
    }
    if (result?.animal_report) {
      const { id, name, family_id, ...animals } = result.animal_report;
      entries.push("\n" + summarize(animals));
    }
    if (result?.warnings?.length) entries.push("未完成 " + result.warnings.length + " 项 · " + [...new Set(result.warnings.map(safeReason))].slice(0,3).join("、"));
    if (Array.isArray(result?.ingredients)) {
      for (const item of result.ingredients) {
        entries.push("\n" + item.name + "　库存 " + item.owned + "　邮件 " + item.in_mail
          + "　需要 " + item.needed + "　已领 " + item.claimed);
      }
    }
    for (const [key, title] of [["tools", "库存"], ["received", "获得"], ["consumed", "消耗"]]) {
      const items = result?.[key];
      if (items && typeof items === "object") {
        entries.push("\n" + title + "　叉子 " + (items[184] ?? 0) + "　火箭 " + (items[185] ?? 0)
          + "　炸弹 " + (items[186] ?? 0) + (items.score != null ? "　分数 " + items.score : ""));
      }
    }
    return entries.join("　") || "已收到响应";
  }

  function reportTime(raw) {
    if (!raw || String(raw).startsWith("0001-01-01")) return "—";
    const date = new Date(raw);
    return Number.isFinite(date.getTime()) ? date.toLocaleString("zh-CN", {hour12: false}) : "未返回";
  }

  function reportText(tag, text, style) {
    const node = document.createElement(tag);
    node.textContent = text;
    if (style) node.className = style;
    return node;
  }

  function scheduleReport(container, result) {
    if (!Array.isArray(result.jobs) || !result.jobs.length) {
      container.append(reportText("p", result.jobs ? "尚无任务" : "未返回任务详情"));
      return;
    }
    const scroll = document.createElement("div");
    scroll.className = "table-scroll";
    const table = document.createElement("table");
    const heading = table.createTHead().insertRow();
    for (const text of ["任务", "开关", "执行状态", "下次执行", "上次执行", "最近错误"]) {
      heading.append(reportText("th", text));
    }
    const body = table.createTBody();
    for (const task of result.jobs) {
      const row = body.insertRow();
      const label = task.name?.startsWith("boss-prize/") ? "延迟领奖 · " + task.name.slice(11)
        : jobs.get(task.name) || task.name || "未命名";
      row.insertCell().textContent = label;
      row.insertCell().textContent = task.enabled ? "已开启" : "已关闭";
      row.insertCell().textContent = task.running ? "执行中" : task.enabled ? "等待" : "已停止";
      row.insertCell().textContent = reportTime(task.next_run);
      row.insertCell().textContent = reportTime(task.last_run);
      const error = row.insertCell();
      if (task.running) row.className = "running";
      if (task.last_error) {
        error.className = "error";
        error.textContent = safeReason(task.last_error);
      } else error.textContent = "—";
    }
    scroll.append(table);
    container.append(scroll);
  }

  function resourceReport(container, result, action) {
    const event = action === "event-status";
    if (event && result.rotation) {
      const r = result.rotation;
      if (r.current) {
        container.append(reportText("strong", "推测本期　" + r.current + "（编号 " + r.latest_id + "）"));
        container.append(reportText("p", "按旧版每 14 天轮换的顺序，下一期预计为" + r.next + "。接口未提供切换时间。"));
      } else {
        container.append(reportText("p", r.reason || "当前活动无法判断"));
      }
      if (r.evidence?.length) container.append(reportText("p", "游戏服活动编号　" + r.evidence.join(" · ")));
      if (r.server_time) container.append(reportText("p", "游戏服时间　" + r.server_time + "（北京时间）"));
    }
    const names = event ? {
      richman_dice: "骰子", clamp: "夹子", snowball: "糖果炮弹", firewood: "柴火",
      beach_items_182: "铲子", can_throw_dice: "骰子充足", can_shovel: "铲子充足",
    } : {
      boss_cannon: "炮弹", summon_boss_stone: "召唤石", boss_id: "我的龙", hp: "剩余血量",
      prize_count: "奖励数量", help_count: "助战数量",
    };
    const stats = document.createElement("dl");
    for (const [key, title] of Object.entries(names)) {
      const pair = document.createElement("div");
      const value = result[key];
      const display = value == null ? "未返回" : value === "" ? "无"
        : typeof value === "boolean" ? (value ? "是" : "否") : String(value);
      pair.append(reportText("dt", title), reportText("dd", display));
      stats.append(pair);
    }
    container.append(stats);
    const lists = event ? [["resources", "活动库存"]] : [["prize_ids", "奖励编号"], ["help_bosses", "助战详情"]];
    for (const [key, title] of lists) {
      const items = result[key];
      if (!Array.isArray(items) || !items.length) continue;
      const list = document.createElement("ul");
      for (const item of items) list.append(reportText("li", item));
      container.append(reportText("strong", title), list);
    }
    if (result.unavailable?.length) container.append(reportText("p", "未返回　" + result.unavailable.join("、")));
    if (result.note) container.append(reportText("p", result.note));
  }

  // Cache only the rendered, allowlisted fields for the initiating account.
  // The periodic account refresh preserves table scroll position.
  function detailReport(action, label, rows) {
    const node = document.createElement("div");
    let failures = 0;
    for (const row of rows) {
      const block = document.createElement("div");
      const account = accounts.get(row.id);
      block.append(reportText("h4", account ? identity(account) : row.id));
      if (row.error || !row.result) {
        failures++;
        block.append(reportText("p", "查询失败 · " + safeReason(row.error), "error"));
      } else if (action === "scheduled-tasks") {
        scheduleReport(block, row.result);
      } else resourceReport(block, row.result, action);
      node.append(block);
    }
    const counts = rows.length > 1 ? "　成功 " + (rows.length - failures) + "　失败 " + failures : "";
    const stamp = reportTime(new Date());
    return {heading: label + counts + "\n查询于 " + stamp + "（浏览器本地时间）", node};
  }

  function safeReason(value) {
    const text = String(value || "");
    if (!text || /https?:|token|password|secret|@tcp|bearer|authorization|[a-z0-9+/_=]{32}/i.test(text)) return "请检查账号连接状态";
    if (/context deadline exceeded|Client\.Timeout/i.test(text)) return "操作超时，结果未确认，请先核对执行进度";
    if (/context canceled/i.test(text)) return "操作已取消，请核对执行进度";
    return text.slice(0, 200);
  }

  function showGuildErrors(account) {
    const errors = new Map();
    let count = 0;
    for (const row of accounts.values()) {
      if (!row.last_error || !guildKey(account) || guildKey(row) !== guildKey(account)) continue;
      const reason = safeReason(row.last_error);
      errors.set(reason, (errors.get(reason) || 0) + 1);
      count++;
    }
    byId("guild-errors").hidden = !count;
    byId("guild-error-count").textContent = "公会 " + guildKey(account) + " · 最近有异常的账号 " + count + " 个";
    byId("guild-error-list").replaceChildren(...[...errors].map(([reason, n]) => reportText("p", n + " 个账号 · " + reason)));
  }

  function dailyReceipt(row, action) {
    const r = row.result;
    if (!r) return {state: "missing", text: row.error ? safeReason(row.error) : "未收到回执"};
    const lines = [];
    const counts = [];
    if (typeof r.signed === "boolean") counts.push(r.signed ? "本次已签到" : "本次未确认签到");
    if (Number.isFinite(r.steps)) counts.push("执行步骤 " + r.steps);
    if (action === "family-sign" || action === "sign-rewards" || action === "reward-sweep") {
      counts.push("签到奖励本次新领 " + (r.sign_prizes?.length || 0) + " 档");
      if (r.prior_sign_prizes?.length === 3) counts.push("今日三档此前均已领取，无需重复领取");
      else if (r.prior_sign_prizes?.length) counts.push("此前已领第 " + r.prior_sign_prizes.join("、"));
    }
    if (r.daily_checked === false && action !== "sign-rewards") counts.push("每日任务未完成检查");
    if (r.daily_checked !== false && action !== "sign-rewards" && action !== "daily-progress" && Number.isFinite(r.claimed)) counts.push("本次领取每日任务 " + r.claimed);
    if (r.daily_checked !== false && action !== "sign-rewards" && Number.isFinite(r.already_claimed)) counts.push("每日任务此前已领 " + r.already_claimed);
    if (action === "daily-progress" && !r.available?.length && !r.task_errors?.length) counts.push("暂无可领取任务");
    if (Number.isFinite(r.drawn)) counts.push("转盘 " + r.drawn + " 次，攻击 " + r.attacks + " 次，偷取 " + r.steals + " 次");
    if (Number.isFinite(r.guild_claimed)) counts.push("本次领取公会任务 " + r.guild_claimed);
    if (counts.length) lines.push(counts.join("　"));
    for (const [key, label] of [
      ["sign_prizes", "签到奖励"], ["available", "待领"], ["pending", "未完成"],
      ["notes", "日常明细"], ["gift_notes", "礼盒"], ["sign_notes", "签到明细"], ["task_errors", "任务异常"], ["sign_errors", "签到异常"]
    ]) {
      if (!Array.isArray(r[key])) continue;
      if (!r[key].length && !["sign_prizes", "available", "pending"].includes(key)) continue;
      lines.push(label + " " + (r[key].map(safeReason).join("、") || "无"));
    }
    if (r.reason) lines.push(safeReason(r.reason));
    if (!lines.length) lines.push(summarize(r));
    if (row.error) lines.push(safeReason(row.error));
    const partial = row.error || r.task_errors?.length || r.sign_errors?.length;
    return {state: partial ? "partial" : "ok", text: lines.join("\n")};
  }

  function signAttendance(rows) {
    const groups = new Map();
    for (const row of rows) {
      const family = row.result?.family_id || accounts.get(row.id)?.family_id || "未知";
      if (!groups.has(family)) groups.set(family, {yes:[], no:[], unknown:[], totals:new Set()});
      const g = groups.get(family);
      const r = row.result;
      const name = row.id + " " + (r?.nickname || accounts.get(row.id)?.name || "");
      if (row.error || typeof r?.guild_signed !== "boolean") {
        g.unknown.push(name + " · " + safeReason(row.error || "状态未返回"));
        continue;
      }
      (r.guild_signed ? g.yes : g.no).push(name);
      if (Number.isInteger(r.sign_count) && r.members > 0) g.totals.add(r.sign_count + "/" + r.members);
    }
    const lines = [];
    for (const [id, g] of groups) {
      lines.push("公会 " + id + " · 游戏服汇总 " + ([...g.totals].join("、") || "未返回"),
        "本次逐号核对　已签到 " + g.yes.length + "　未签到 " + g.no.length + "　未确认 " + g.unknown.length);
      if (g.totals.size > 1 || [...g.totals].some(value => {
        const [signed, total] = value.split("/").map(Number);
        return g.yes.length > signed || g.no.length > total - signed;
      })) lines.push("公会汇总与个人状态不一致，不能按差额认定漏签。");
      for (const [title, names] of [["未签到",g.no],["未确认",g.unknown],["已签到",g.yes]]) {
        if (names.length) lines.push(title, ...names);
      }
    }
    return lines.join("\n");
  }

  function summarizeDaily(rows, action) {
    const lines = [];
    const receipts = rows.map(row => dailyReceipt(row, action));
    if (rows.length > 1) {
      const partial = receipts.filter(r => r.state === "partial").length;
      const missing = receipts.filter(r => r.state === "missing").length;
      lines.push("账号 " + rows.length + "　收到回执 " + (rows.length - missing) + "（其中部分异常 " + partial + "）　无回执 " + missing);
      const totals = [];
      for (const [key, label] of [
        ["sign_prizes", "签到奖励新领"], ["prior_sign_prizes", "签到奖励此前已领"], ["claimed", "本次领取每日任务"], ["guild_claimed", "本次领取公会任务"],
        ["already_claimed", "每日任务此前已领"], ["available", "待领"], ["pending", "未完成"]
      ]) {
        if (action === "sign-rewards" && key !== "sign_prizes" && key !== "prior_sign_prizes") continue;
        if (key === "claimed" && action === "daily-progress") continue;
        const values = rows.map(({result}) => {
          if (!result) return;
          if (result.daily_checked === false && ["claimed","already_claimed"].includes(key)) return;
          if (key === "sign_prizes" && (action === "family-sign" || action === "sign-rewards" || action === "reward-sweep")) return result.sign_prizes?.length || 0;
          return Array.isArray(result[key]) ? result[key].length : result[key];
        }).filter(Number.isFinite);
        if (values.length) totals.push(label + " " + values.reduce((a,b) => a + b, 0) + " 项");
      }
      if (totals.length) lines.push("已返回的任务与奖励合计　" + totals.join("　"));
    }
    for (const [i, receipt] of receipts.entries()) {
      const prefix = rows[i].id ? rows[i].id + "　" : "";
      const status = {missing: "无回执 · ", partial: "部分异常 · ", ok: ""}[receipt.state];
      lines.push(prefix + status + receipt.text);
    }
    return lines.join("\n\n");
  }

  function summarizeBatch(results, action) {
    if (dailyActions.has(action)) return summarizeDaily(results, action);
    const lines = [];
    const success = results.filter(row => !row.error);
    if (action === "claim-return-gift") {
      const counts = ["本次新领", "此前已领", "无回归资格"].map(label =>
        label + " " + success.filter(row => row.result?.return_gift === label).length);
      counts.push("失败或未确认 " + (results.length - success.length));
      lines.push(counts.join("　"));
    } else if (action === "animal-board") {
      const pulling = success.filter(row => row.result?.own_row).length;
      const unknown = success.filter(row => !row.result?.own_row && row.result?.worker_busy).length;
      lines.push("在拉 " + pulling + "　空闲 " + (success.length - pulling - unknown) + "　忙碌未定位 " + unknown + "　查询失败 " + (results.length - success.length));
      const counts = new Map();
      for (const {id, result} of success) {
        const family = accounts.get(id)?.family_id || "未加入";
        if (!counts.has(family)) counts.set(family, new Map());
        const guild = counts.get(family);
        if (result.own_row) guild.set(result.own_row, (guild.get(result.own_row) || 0) + 1);
      }
      for (const [family, guild] of counts) {
        const totals = [...guild].sort(([a], [b]) => a - b).map(([row, n]) => row + " 行 " + n + " 人");
        lines.push("公会 " + family + " · 本次查询账号分布　" + (totals.join("、") || "未查到在拉账号"));
      }
    } else if (action === "cancel-pull") {
      const cancelled = success.filter(row => row.result?.cancelled === true).length;
      const idle = success.filter(row => row.result?.cancelled === false).length;
      lines.push("确认离队 " + cancelled + "　原本未拉取 " + idle + "　失败或未确认 " + (results.length - cancelled - idle));
    } else if (action === "pull-animals") {
      const pulled = success.filter(row => row.result?.pulled).length;
      const saved = success.filter(row => row.result?.pull_rows != null).length;
      const cancelled = success.filter(row => row.result?.cancelled).length;
      const summary = ["确认新入队 " + pulled];
      const checked = results.filter(row => row.result?.final_checked);
      if (checked.length) {
        summary.push("最终在队 " + checked.filter(row => row.result.own_row).length + "（已核对 " + checked.length + "/" + results.length + " 个账号）");
      }
      const filled = success.filter(row => row.result?.filled).length;
      if (filled) summary.push("其中补位 " + filled);
      if (saved) summary.push("仅保存规则 " + saved);
      if (cancelled) summary.push("已取消 " + cancelled);
      summary.push("跳过 " + (success.length - pulled - saved - cancelled), "失败 " + (results.length - success.length));
      lines.push(summary.join("　"));
    } else lines.push("响应 " + success.length + "　失败 " + (results.length - success.length));
    if (["family-energy", "family-report"].includes(action)) {
      const byGuild = new Map();
      for (const row of success) {
        const guild = row.result.family_id || "未加入";
        if (!byGuild.has(guild)) byGuild.set(guild, []);
        byGuild.get(guild).push(row.result);
      }
      for (const [guild, rows] of byGuild) {
        const totals = [];
        for (const key of ["energy", "mail_energy", "day_draw", "wheel_times", "boss_cannon", "summon_boss_stone"]) {
          const values = rows.map(row => row[key]).filter(Number.isFinite);
          if (!values.length) continue;
          const total = values.reduce((sum, value) => sum + value, 0);
          const coverage = values.length < rows.length ? "（" + values.length + " 个账号）" : "";
          totals.push(fields[key] + " " + total + coverage);
        }
        lines.push("公会 " + guild + " · 已返回 " + rows.length + " 个账号\n" + totals.join("　"));
      }
    }
    for (const row of results) {
      const prefix = row.result?.id ? "" : row.id + "　";
      lines.push(prefix + (row.error ? "执行失败 · " + safeReason(row.error) + (row.result ? " · " + summarize(row.result) : "") : summarize(row.result)));
    }
    return lines.join("\n\n");
  }

  let logVersion = 0;
  async function refreshLogs() {
    if (signal.aborted || !current || byId("records").hidden || document.hidden) return;
    const version = ++logVersion;
    const id = current;
    try {
      const data = await api(accountPath(id) + "/logs");
      if (version !== logVersion || id !== current) return;
      const rows = (data.logs || []).sort((a, b) => Date.parse(b.time) - Date.parse(a.time)).map(entry => {
        const row = document.createElement("tr");
        const label = actionLabels.get(entry.action) || entry.action || "账号操作";
        for (const text of [new Date(entry.time).toLocaleString(), label, entry.ok ? (entry.detail ? safeReason(entry.detail) : "完成") : (entry.detail ? safeReason(entry.detail) : "失败"), entry.duration_ms + " ms"]) {
          row.insertCell().textContent = text;
        }
        if (!entry.ok) row.className = "error";
        return row;
      });
      byId("log-list").replaceChildren(...rows);
      byId("log-status").textContent = rows.length ? "最近 " + rows.length + " 条记录" : "暂无执行记录";
    } catch (err) {
      if (version === logVersion && id === current) byId("log-status").textContent = "日志读取失败，" + failure(err);
    }
  }

  const picker = byId("account-picker");
  function directory(open) {
    picker.setAttribute("aria-expanded", String(open));
    byId("picker-label").textContent = open ? "收起账号" : "切换账号";
  }
  picker.onclick = () => directory(picker.getAttribute("aria-expanded") !== "true");
  document.addEventListener("keydown", event => {
    if (event.isComposing || root.querySelector("dialog[open]")) return;
    if (event.key === "Escape" && picker.offsetWidth && picker.getAttribute("aria-expanded") === "true") {
      directory(false);
      picker.focus();
    }
    if (event.key !== "/" || event.metaKey || event.ctrlKey || event.altKey ||
        event.target.closest("input,select,textarea,[contenteditable]")) return;
    event.preventDefault();
    if (picker.offsetWidth) directory(true);
    byId("search").focus();
  }, {signal});
  const resultLink = byId("result-link");
  let resultTimer;
  function hideResult() {
    clearTimeout(resultTimer);
    resultLink.hidden = true;
  }
  byId("hide-result").onclick = hideResult;
  byId("view-result").onclick = () => {
    hideResult();
    byId("results").scrollIntoView({block:"start"});
    byId("output").focus({preventScroll:true});
  };
  signal.addEventListener("abort", hideResult, {once:true});
  byId("output").tabIndex = -1;
  function filterView(id) {
    return byId(id).querySelector('[aria-pressed="true"]').dataset.view;
  }
  function setupFilter(id, apply) {
    const group = byId(id);
    group.onclick = event => {
      event.stopPropagation();
      const selected = event.target.closest("button");
      if (!selected) return;
      for (const item of group.children) item.setAttribute("aria-pressed", String(item === selected));
      apply();
    };
  }
  const accountList = byId("accounts");
  const toggleGuilds = byId("toggle-guilds");
  const expanded = new Set();
  const searchCollapsed = new Set();

  function renderList() {
    const main = accounts.get(owner.id);
    ownerButton.disabled = !main;
    ownerButton.setAttribute("aria-current", String(current === owner.id));
    if (main) {
      byId("owner-name").textContent = main.name || "未命名";
      byId("owner-guild").textContent = "主账号 · " + (guildKey(main) ? "公会 " + guildKey(main) : "未加入公会");
    }

    const filter = byId("search").value.trim().toLowerCase();
    const view = filterView("account-filters");
    const groups = groupAccounts(accounts, owner.id, filter).map(group => ({
      ...group, members: group.members.filter(a => view === "all" ||
        (view === "busy" ? a.busy || a.queued : a.last_error)),
    })).filter(group => group.members.length);
    const narrowing = !!filter || view !== "all";
    const count = groups.reduce((total, group) => total + group.members.length, 0);
    const scroll = accountList.scrollTop;
    const isOpen = key => narrowing ? !searchCollapsed.has(key) : expanded.has(key);
    const updateToggle = () => {
      toggleGuilds.hidden = !groups.length;
      toggleGuilds.textContent = groups.every(g => isOpen(g.key)) ? "全部收起" : "全部展开";
    };
    const sections = groups.map(({key, label, members}, index) => {
      const section = document.createElement("div");
      section.className = "guild-section";
      const title = document.createElement("button");
      title.className = "guild-toggle";
      const list = document.createElement("div");
      list.id = "guild-members-" + index;
      title.setAttribute("aria-controls", list.id);
      title.append(reportText("span", label), reportText("small", members.length + " 个"));
      for (const account of members) {
        const button = document.createElement("button");
        button.className = "account-entry";
        const state = account.last_error ? "异常" : account.busy ? "执行中" : account.queued ? "排队中" : "";
        const name = account.name || "未命名";
        button.append(reportText("span", name));
        button.title = [name, account.id, state].filter(Boolean).join(" · ");
        if (state) {
          const marker = reportText("b", state);
          if (account.last_error) marker.className = "error";
          button.append(marker);
        }
        button.append(reportText("small", "ID " + account.id));
        button.setAttribute("aria-current", String(account.id === current));
        if (account.id === current) title.classList.add("has-current");
        button.onclick = () => chooseAccount(account.id);
        list.append(button);
      }
      function show(open) {
        title.setAttribute("aria-expanded", String(open));
        list.hidden = !open;
        if (narrowing) {
          if (open) searchCollapsed.delete(key);
          else searchCollapsed.add(key);
        } else if (open) expanded.add(key);
        else expanded.delete(key);
      }
      show(isOpen(key));
      title.onclick = () => { show(list.hidden); updateToggle(); };
      section.append(title, list);
      return {section, show};
    });
    toggleGuilds.onclick = () => {
      const open = !groups.every(g => isOpen(g.key));
      for (const section of sections) section.show(open);
      updateToggle();
    };
    updateToggle();
    accountList.replaceChildren(...sections.map(group => group.section));
    accountList.scrollTop = scroll;
    byId("notice").textContent = narrowing
      ? (count ? "匹配 " + count + " 个子账号" : "没有匹配的子账号")
      : groups.filter(g => g.key).length + " 个公会 · " + count + " 个子账号";
  }

  function chooseAccount(id) {
    select(id);
    if (picker.offsetWidth) {
      directory(false);
      picker.focus({preventScroll:true});
    }
    workspace.scrollIntoView({block:"start"});
  }

  function updateScope() {
    const account = accounts.get(current);
    const batch = scope.value !== "single";
    byId("scope-label").classList.toggle("batch", batch);
    const count = !batch || !account ? 1 : scope.value === "all" ? accounts.size :
      [...accounts.values()].filter(a => guildKey(a) === guildKey(account)).length;
    const summary = batch ? "批量操作 · " + count + " 个账号" : "1 个账号";
    if (byId("scope-count").textContent !== summary) byId("scope-count").textContent = summary;
  }
  function resetScope() {
    scope.value = "single";
    updateScope();
  }

  function renderStatus() {
    const account = accounts.get(current);
    workspace.hidden = !account;
    byId("empty").hidden = !!account;
    if (!account) return;

    const isOwner = account.id === owner.id;
    workspace.querySelector('[data-command="delete"]').hidden = isOwner;
    byId("owner-protected").hidden = !isOwner;
    const active = account.jobs || [];
    byId("current").replaceChildren(reportText("span", account.name || "未命名"), reportText("small", "ID " + account.id));
    byId("status").classList.toggle("running", !!account.busy);
    byId("status").textContent = [
      "公会 " + (account.family_id || "未加入"), account.busy ? "执行中" : "空闲",
      "排队 " + account.queued, "自动任务 " + active.length,
    ].join("　");
    byId("warning").textContent = account.last_error ? "最近一次操作异常 · " + safeReason(account.last_error) : "";
    showGuildErrors(account);
    renderAnimalControls(account);
    const family = scope.options[1];
    family.disabled = !account.family_id || account.family_id === "0";
    family.textContent = family.disabled ? "未加入公会" : "公会 " + account.family_id;
    if (family.disabled && scope.value === "family") resetScope();
    updateScope();
    for (const button of byId("jobs").querySelectorAll("button")) {
      const running = active.includes(button.dataset.job);
      button.previousElementSibling.textContent = running ? "已开启" : "未开启";
      button.textContent = running ? "关闭" : "开启";
      button.setAttribute("aria-label", (running ? "关闭" : "开启") + jobs.get(button.dataset.job));
      button.classList.toggle("enabled", running);
    }
    filterJobs();
    const busy = pending.has(current) || pending.has("batch");
    byId("results").classList.toggle("loading", busy);
    for (const button of workspace.querySelectorAll("[data-action],[data-job],[data-command],[data-coop]")) {
      button.disabled = busy || (button.hasAttribute("data-coop") && pending.size > 0);
    }
    const report = historyById.get(current);
    const heading = report?.heading || report || "尚无操作记录";
    const output = byId("output");
    if (output.textContent !== heading) {
      output.textContent = heading;
      output.scrollTop = 0;
    }
    const details = byId("report-details");
    details.hidden = !report?.node;
    if (report?.node && details.firstChild !== report.node) details.replaceChildren(report.node);
    if (details.hidden && details.firstChild) details.replaceChildren();
  }

  function select(id) {
    revision++;
    logVersion++;
    byId("log-list").replaceChildren();
    byId("log-status").textContent = "正在读取日志…";
    hideResult();
    const changed = current !== id;
    current = id;
    if (changed && id !== owner.id && accounts.has(id)) {
      const key = guildKey(accounts.get(id));
      expanded.add(key);
      searchCollapsed.delete(key);
    }
    resetScope();
    for (const input of workspace.querySelectorAll("input")) if (!input.closest("#guild-daily-panel") && !planFields.contains(input)) input.value = input.defaultValue;
    for (const select of workspace.querySelectorAll("select")) if (!planFields.contains(select)) select.selectedIndex = 0;
    byId("target_score").disabled = false;
    byId("pull-rows").value = accounts.get(id)?.pull_rows || "";
    byId("play").href = accountPath(id) + "/play?owner=" + encodeURIComponent(owner.id);
    renderList();
    if (changed && id && id !== owner.id) {
      const selected = accountList.querySelector('[aria-current="true"]');
      if (selected) {
        selected.focus({preventScroll: true});
        const box = selected.getBoundingClientRect();
        const area = accountList.getBoundingClientRect();
        if (box.top < area.top || box.bottom > area.bottom) accountList.scrollTop += box.top - area.top - 44;
      }
    }
    renderStatus();
    if (id) refreshCurrent();
    refreshLogs();
  }

  // A late request must never replace a newer selection or a completed action.
  async function refreshCurrent() {
    if (signal.aborted || !current || polling || document.hidden) return;
    const version = revision;
    polling = true;
    try {
      const account = await api(accountPath(current));
      if (version !== revision || account.id !== current) return;
      const previous = accounts.get(current);
      accounts.set(current, account);
      if (previous?.name !== account.name || previous?.family_id !== account.family_id ||
          previous?.busy !== account.busy || previous?.queued !== account.queued || previous?.last_error !== account.last_error) {
        if (current !== owner.id) expanded.add(guildKey(account));
        renderList();
      }
      renderStatus();
    } catch (err) {
      if (version !== revision) return;
      if (err.message === "404") {
        accounts.delete(current);
        historyById.delete(current);
        select("");
      } else {
        byId("warning").textContent = "状态刷新失败，当前显示上次结果。";
      }
    } finally {
      polling = false;
    }
  }

  async function load() {
    const version = ++listVersion;
    byId("notice").textContent = "正在读取账号…";
    try {
      const data = await api("/api/accounts");
      if (version !== listVersion) return;
      accounts.clear();
      for (const account of data.accounts || []) accounts.set(account.id, account);
      for (const id of historyById.keys()) if (!accounts.has(id)) historyById.delete(id);
      select(accounts.has(current) ? current : accounts.has(owner.id) ? owner.id : "");
    } catch (err) {
      if (version === listVersion) byId("notice").textContent = "读取失败，" + failure(err);
    }
  }

  for (const [job, title] of jobs) {
    const row = document.createElement("div");
    const button = document.createElement("button");
    button.dataset.job = job;
    const detail = document.createElement("div");
    const timing = document.createElement("small");
    timing.textContent = schedules[job];
    detail.append(title, timing);
    row.append(detail, document.createElement("span"), button);
    byId("jobs").append(row);
  }

  function filterJobs() {
    const view = filterView("job-filters");
    const filter = byId("job-search").value.trim().toLowerCase();
    let visible = 0;
    for (const row of byId("jobs").children) {
      const button = row.querySelector("button");
      const on = button.classList.contains("enabled");
      row.hidden = (view !== "all" && on !== (view === "on")) ||
        !jobs.get(button.dataset.job).toLowerCase().includes(filter);
      if (!row.hidden) visible++;
    }
    byId("no-jobs").hidden = visible > 0;
  }
  setupFilter("job-filters", filterJobs);
  byId("job-search").oninput = filterJobs;

  function buildAction(button, account) {
    const { action, params, query, note } = button.dataset;
    const search = new URLSearchParams(query);
    const details = [button.textContent];
    for (const spec of params?.split(" ") || []) {
      const [key, id = key] = spec.split("=");
      const input = byId(id);
      if (input.disabled) continue;
      if (!input.reportValidity()) return;
      const value = input.value.trim();
      if (value) search.set(key, value);
      const visible = input.selectedOptions?.[0].textContent || value || input.placeholder;
      details.push(input.parentElement.firstChild.textContent.trim() + " " + visible);
    }
    const batch = scope.value !== "single" && !button.closest("#coop");
    let base = accountPath(account.id);
    let target = identity(account);
    if (batch) {
      if (["gift-piece", "police-enemy", "approve-friends"].includes(action)) {
        alert("此操作只支持单个账号，请先将范围切换为仅当前账号。");
        return;
      }
      const all = scope.value === "all";
      if (!all && (!account.family_id || account.family_id === "0")) return;
      search.set(all ? "scope" : "familyId", all ? "all" : account.family_id);
      const count = [...accounts.values()].filter(a => all || a.family_id === account.family_id).length;
      target = (all ? "全部账号" : "公会 " + account.family_id) + "，预计 " + count + " 个账号";
      if (action === "pull-animals" && !all && accounts.get(owner.id)?.family_id === account.family_id) {
        const mode = byId("fill-leader").value;
        search.set("fill_leader", mode);
        if (mode === "0") details.push("严格按原规则，不跟随主账号补位。");
        else details.push("规则内没有空位时，允许空闲子账号跟随主账号补位，可超出原行号。保留已有队伍，停拉和指定跟随账号除外。");
      }
      base = "/api/batch";
    }
    if (action === "police-enemy") {
      if (search.get("target") === account.id) return alert("不能通缉当前账号。");
      if (search.get("follow_draw") === "1") {
        details.push("通缉受理后会领取能量并转盘，最多 160 次、最高 5 倍，可能消耗 800 能量。遇到攻击或偷取事件会停止。");
      }
    }
    if (search.has("max_mails")) {
      details.push("只领取符合条件的邮件并标记已读。每个账号最多领取 " + search.get("max_mails") + " 封，超出上限时该账号拒绝领取。");
    }
    if (note) details.push(note);
    if ((batch || !readOnly.has(action)) &&
        !confirm(target + "\n" + details.join("\n") + "\n确认执行？")) return;
    if (action === "police-enemy") search.set("confirmed", "1");
    resetScope();
    if (!batch && action === "scheduled-tasks") return {path: base + "/jobs", method: "GET", label: target + " · " + button.textContent};
    return { path: base + "/actions/" + action + (search.size ? "?" + search : ""), batch, label: target + " · " + button.textContent };
  }

  async function buildCoop(button, account) {
    const name = button.dataset.coop;
    const search = new URLSearchParams({id: account.id});
    const details = ["多账号协作 · " + button.textContent, "当前账号 " + identity(account)];
    const group = byId("coop-group").value;
    const version = revision;
    pending.add("batch");
    renderStatus();
    let config;
    try {
      config = await api("/api/settings");
    } catch (err) {
      if (!signal.aborted && current === account.id) alert("无法核对协作配置，本次操作已取消。");
      return;
    } finally {
      pending.delete("batch");
      renderStatus();
    }
    if (current !== account.id || version !== revision || byId("coop").hidden) return;
    if (name === "piece-transfer") {
      const limit = byId("piece-transfer-limit");
      if (!limit.reportValidity()) return;
      search.set("limit", limit.value);
      details.push("本次最多 " + limit.value + " 片，供料名单 " + (config.piece_donors || "未配置"));
    } else if (name === "material-exchange") {
      details.push("活动 " + (config.active_name || "未配置") + "，供料名单 " + (config.material_donors || "未配置"));
    } else if (name === "one-son-attack-boss") {
      if (group !== byId("coop-group").value) return;
      search.set("group", group);
      details.push("第 " + group + " 组　" + (config[bossGroups[Number(group) - 1]] || "未设置"));
    } else if (name === "son-attack-boss") {
      for (const key of ["mmBoss1", "cowBoss1", "boss3"]) {
        details.push("第 " + (bossGroups.indexOf(key) + 1) + " 组　" + (config[key] || "未设置"));
      }
    } else if (name === "friend-gift" || name === "family-gifts") {
      details.push("赠送账号　" + (config.friendGiftUids || "未设置"));
      if (name === "family-gifts") details.push("接收公会　" + (config.friendGiftFamily || "未设置"));
      else details.push("接收账号　" + identity(account));
      details.push("启用的赠送活动　" + [config.active_name, config.active_name2].filter(a => ["糖果树","骰子活动"].includes(a)).join("、"));
    } else if (name === "help-me-beach") {
      details.push("助手名单　" + (config.beachHelpUids || "未设置"));
    } else if (name === "all-beach-help") {
      details.push("全部已登录账号，当前列表共 " + accounts.size + " 个", "外部助力目标　" + (config.outbeachneedhelps || "无"));
    }
    details.push(button.dataset.note, "将操作多个账号。已完成的步骤无法撤回，确认执行？");
    if (!confirm(details.join("\n"))) return;
    return {path: "/api/coop/" + name + "?" + search, coop: true, label: details[0]};
  }

  function pullLabel(raw) {
    const rows = String(raw || "").trim();
    if (!rows || rows === "-1" || rows === "0") return rows ? "停拉" : "未设置（停拉）";
    const digits = rows.replaceAll(",", "");
    if (digits === "123456") return "全拉（1–6 行）";
    return "第 " + [...digits].join("、") + " 行";
  }

  const overview = byId("pull-overview");
  let overviewVersion = 0;
  overview.addEventListener("toggle", async () => {
    const version = ++overviewVersion;
    if (!overview.open) return;
    const summary = byId("pull-summary");
    const list = byId("pull-groups");
    list.replaceChildren();
    summary.textContent = "正在读取已保存的规则…";
    try {
      const [data, plan] = await Promise.all([api("/api/accounts"), api("/api/animals")]);
      if (version !== overviewVersion) return;
      const groups = groupAccounts(new Map(data.accounts.map(a => [a.id, a])), null, "");
      const front = new Set((plan.reset_three_guilds || "").split(",").filter(Boolean));
      summary.textContent = reportTime(new Date()) + " · " + data.accounts.length + " 个账号 · 07:05 公会对战分配" + (plan.morning ? "已开启，可能覆盖行号" : "已关闭");
      for (const g of groups) {
        const panel = document.createElement("details");
        const rules = new Map();
        let follows = 0;
        const table = document.createElement("table");
        const head = table.createTHead().insertRow();
        for (const title of ["账号", "当前规则", "跟随名单", "06:00 重置为", "单号周期拉取"]) head.append(reportText("th", title));
        const body = table.createTBody();
        for (const a of g.members) {
          const rule = pullLabel(a.pull_rows);
          rules.set(rule, (rules.get(rule) || 0) + 1);
          const follow = (a.follow_uids || "").trim();
          if (follow) follows++;
          const reset = a.jobs.includes("reset-rows") ? (front.has(g.key) ? "1–3 行" : "1–6 行") : "不重置";
          const row = body.insertRow();
          for (const value of [a.id + (a.id === owner.id ? "（主号）" : ""), rule, follow || "无", reset, a.jobs.includes("auto-pull") ? "开启" : "关闭"]) {
            row.insertCell().textContent = value;
          }
        }
        const counts = [...rules].map(([rule, n]) => rule + " × " + n).join("，");
        panel.append(reportText("summary", g.label + " · " + counts + (follows ? " · 指定跟随 " + follows + " 个" : "")));
        const scroll = document.createElement("div");
        scroll.className = "table-scroll";
        scroll.append(table);
        panel.append(scroll);
        list.append(panel);
      }
    } catch (err) {
      if (version === overviewVersion) summary.textContent = "读取规则失败，" + failure(err);
    }
  });

  const planPanel = byId("animal-plan");
  const planFields = byId("animal-settings");
  const planStatus = byId("animal-status");
  const ruleKeys = ["auto_pull_1", "auto_pull_2", "auto_pull_familyIds", "reset_three_guilds"];
  let savedPlan;
  let planReading = false;

  function displayPlan(data) {
    for (const key of ruleKeys) byId(key).value = data[key] || "";
    for (const key of ["periodic", "morning"]) byId("animal-" + key).value = data[key] ? "on" : "off";
    savedPlan = JSON.stringify(readPlan());
  }

  function readPlan() {
    return {
      periodic: byId("animal-periodic").value === "on",
      morning: byId("animal-morning").value === "on",
      ...Object.fromEntries(ruleKeys.map(key => [key, byId(key).value.trim()])),
    };
  }

  function renderAnimalControls(account) {
    const family = guildKey(account);
    const guild = byId("guild-repull");
    guild.hidden = !family;
    const title = byId("repull-title");
    if (title.dataset.family !== family) {
      title.dataset.family = family;
      title.textContent = "公会 " + family + " · 统一规则与重拉";
      byId("repull-rows").value = "";
      guild.open = false;
    }
    const busy = pending.size > 0 || planReading;
    planFields.disabled = busy || !savedPlan;
    byId("repull-rows").disabled = busy;
    for (const button of workspace.querySelectorAll("[data-animal]")) {
      button.disabled = busy || (!savedPlan && !["reload", "repull"].includes(button.dataset.animal));
    }
  }

  function animalStatus(message, error = false) {
    planStatus.textContent = message;
    planStatus.classList.toggle("error", error);
  }

  async function loadPlan() {
    if (planReading || pending.has("batch")) return;
    if (savedPlan && savedPlan !== JSON.stringify(readPlan()) && !confirm("放弃未保存的计划修改并重新读取？")) return;
    planReading = true;
    savedPlan = null;
    animalStatus("正在读取计划…");
    renderStatus();
    try {
      displayPlan(await api("/api/animals"));
      animalStatus("已读取主账号 " + owner.id + " 的计划");
    } catch (err) {
      animalStatus("读取计划失败，" + failure(err), true);
    } finally {
      planReading = false;
      renderStatus();
    }
  }
  planPanel.ontoggle = () => {
    if (planPanel.open && !savedPlan) loadPlan();
  };
  planFields.oninput = () => animalStatus("修改尚未保存，请先保存后再预览或分配。");

  function buildAnimal(button, account) {
    const kind = button.dataset.animal;
    const path = "/api/animals";
    const all = "主账号 " + owner.id + " 名下全部 " + accounts.size + " 个账号";
    if (kind === "reload") {
      loadPlan();
      return;
    }
    if (kind === "repull") {
      const input = byId("repull-rows");
      const family = guildKey(account);
      if (!family || !input.reportValidity()) return;
      const rows = input.value;
      const count = [...accounts.values()].filter(a => guildKey(a) === family).length;
      const label = "公会 " + family + " · " + count + " 个账号";
      const impact = rows === "0" ? "仅保存停拉规则，保留现有队伍" : rows === "-1" ? "停拉并取消现有队伍" : "取消原有队伍，改为拉取第 " + rows.replaceAll(",", "").split("").join("、") + " 行";
      if (!confirm("主账号 " + owner.id + " · " + label + "\n" + impact + "。确认执行？")) return;
      return {animal: kind, path: path + "/repull", batch: true, payload: {family_id: family, rows}, label: label + " · " + impact};
    }
    if (!savedPlan) return;
    const plan = readPlan();
    if (kind !== "save" && savedPlan !== JSON.stringify(plan)) return alert("请先保存修改，或重新读取已保存的计划。");
    for (const key of ruleKeys) if (!byId(key).reportValidity()) return;
    if ((kind === "apply" || (kind === "save" && plan.morning)) &&
        (!plan.auto_pull_1 || !plan.auto_pull_2 || (plan.auto_pull_1 === "0" && plan.auto_pull_2 === "0"))) {
      return alert("请填写双方行号，不能同时停拉。");
    }
    const label = all + " · " + button.textContent;
    if (kind === "save") {
      const impact = ["周期拉取 " + (plan.periodic ? "开启" : "关闭"), "每日公会对战分配 " + (plan.morning ? "开启" : "关闭")];
      if (plan.periodic || plan.morning) impact.push("自动任务会改变游戏进度。");
      if (plan.morning) impact.push("每日分配可能取消队伍并重拉，也会取消其他公会中规则为 0 的账号正在拉取的队伍。");
      if (!confirm([label, ...impact, "确认保存？"].join("\n"))) return;
      return {animal: kind, path, batch: true, method: "PUT", payload: plan, label};
    }
    const apply = kind === "apply";
    if (!apply && !confirm(label + "\n每个公会查询一个账号的对战资料，不修改规则或取消队伍。确认预览？")) return;
    if (apply && !confirm(label + "\n将按执行时的对战关系、积分和已保存规则重新计算，可能与预览不同。会修改公会规则、取消队伍并重拉，也会取消其他公会中规则为 0 的账号正在拉取的队伍。确认执行？")) return;
    return {animal: kind, path: path + "/allocate", batch: true, payload: {apply}, label};
  }

  function animalMessage(kind, response) {
    if (kind === "save") {
      displayPlan(response);
      animalStatus("计划已保存");
      return "计划已保存";
    }
    const lines = [];
    if (kind !== "repull") {
      if (!response.pairs?.length) lines.push("未返回公会对战分配");
      for (const pair of response.pairs || []) {
        const side = (id, rows) => "公会 " + (id || "未知") + "（" + (rows === "0" ? "停拉" : rows ? "行号 " + rows : "未分配") + "）";
        const reason = pair.reason ? " · " + safeReason(pair.reason) : "";
        lines.push(side(pair.family_id, pair.rows) + " 对 " + side(pair.enemy_id, pair.enemy_rows) + reason);
      }
      animalStatus(kind === "preview" ? "预览完成，未修改规则。请查看操作结果。" : "分配请求已处理，请查看操作结果。");
    }
    if (response.results?.length) lines.push(summarizeBatch(response.results, "pull-animals"));
    return lines.join("\n") || "未返回账号执行记录，请刷新核对规则。";
  }

  async function guildPermissions() {
    const config = await api("/api/guild-daily");
    const selected = config.catalog.filter(t => config.types.includes(t.id));
    return "\n已保存的公会日常计划 · 转盘消耗达到 " + config.threshold + " 点，最多额外转 " + config.spins + " 次\n" +
      (selected.length ? selected.map(t => t.label + " · " + t.how).join("\n") : "仅检查领奖") + "\n";
  }
  async function buildCommand(button, account) {
    const path = accountPath(account.id);
    const { command, job } = button.dataset;
    const label = button.textContent;
    if (command === "delete") {
      if (account.id === owner.id) return;
      if (!confirm("确认删除账号 " + identity(account) + "？")) return;
      return { path, method: "DELETE", label };
    }
    if (command === "reconnect") return { path: path + "/reconnect", label };
    if (command === "save") {
      const input = byId("pull-rows");
      if (!input.reportValidity()) return;
      return { path: path + "/settings", method: "PUT", payload: { pull_rows: input.value }, label };
    }
    if (job) {
      const enabled = !(account.jobs || []).includes(job);
      let permissions = "";
      if (enabled && job === "guild-daily") {
        try { permissions = await guildPermissions(); } catch { return alert("无法读取共用计划，未开启任务。"); }
        if (current !== account.id) return;
      }
      if (enabled && !confirm("为 " + identity(account) + " 开启「" + jobs.get(job) + "」？\n" + schedules[job] + permissions + "。\n服务重启会恢复任务，部分任务会消耗游戏道具。")) return;
      return { path: path + "/settings", method: "PUT", payload: { job, enabled }, label: label + jobs.get(job) };
    }
  }

  function setupGuildPlan() {
    const panel = byId("guild-daily-panel");
    const fields = byId("gd-settings");
    const threshold = byId("gd-threshold");
    const spins = byId("gd-spins");
    const message = byId("gd-message");
    const status = byId("gd-status");
    const save = byId("gd-save");
    const read = byId("gd-read");
    const query = byId("gd-query");
    const entries = new Map();
    let loaded = false, dirty = false, busy = false, snapshot = null;

    panel.addEventListener("click", event => event.stopPropagation());

    function selected() {
      return [...entries.values()].filter(row => row.box.checked && row.task.available);
    }

    function update() {
      const chosen = selected();
      const extra = chosen.some(({task}) => ["5", "6", "7", "8"].includes(task.id)) && spins.valueAsNumber > 0;
      byId("gd-count").textContent = chosen.length ? "允许主动执行 " + chosen.length + " 项" +
        (extra ? " · 最多额外转 " + spins.value + " 次" : "") : "仅检查领奖";
      save.disabled = !dirty;
    }

    function showSnapshot() {
      if (!snapshot) return;
      if (snapshot.rows) {
        const {rows, target} = snapshot;
        const valid = rows.filter(row => !row.error && Array.isArray(row.result?.items));
        const passed = valid.filter(row => row.result.progress >= threshold.valueAsNumber);
        const failed = rows.filter(row => row.error || !Array.isArray(row.result?.items));
        const unknown = new Set(valid.flatMap(row => row.result.items.map(item => item.id)).filter(id => !entries.has(id)));
        status.textContent = target + " · 已查询 " + valid.length + "/" + rows.length + " 个账号，按当前门槛达标 " + passed.length + " 个" +
          (failed.length ? "。查询失败 " + failed.map(row => row.id).join("、") : "") +
          (unknown.size ? "。未识别任务编号 " + [...unknown].join("、") : "");
        status.classList.toggle("error", !!failed.length);
        for (const [key, row] of entries) {
          const matches = valid.flatMap(r => r.result.items.filter(item => item.id === key));
          const done = matches.filter(item => item.claimed).length;
          const available = matches.filter(item => !item.claimed && item.count >= row.task.goal).length;
          row.progress.textContent = matches.length ? "出现 " + matches.length + " 号 · 已领 " + done + " · 待领 " + available + " · 未完成 " + (matches.length - done - available) : "已查账号未出现";
        }
        return;
      }
      const {id, progress, items} = snapshot;
      const states = new Map(items.map(item => [String(item.id), item]));
      const claimed = items.filter(item => item.claimed).length;
      status.classList.remove("error");
      status.textContent = "账号 " + id + " · 今日累计消耗 " + progress + " 点 · 已领 " + claimed + "/" + items.length + " 项";
      for (const [key, row] of entries) {
        const item = states.get(key);
        row.progress.textContent = item ? "进度 " + item.count + "/" + row.task.goal + (item.claimed ? " · 已领" : " · 未领") : "今日未列出";
      }
    }

    function populate(plan) {
      threshold.value = plan.threshold;
      spins.value = plan.spins;
      const list = byId("gd-list");
      list.replaceChildren();
      entries.clear();
      for (const task of plan.catalog) {
        const label = document.createElement("label");
        const box = document.createElement("input");
        box.type = "checkbox";
        box.disabled = !task.available;
        box.checked = task.available && (plan.types || []).includes(task.id);
        const progress = document.createElement("span");
        label.append(box, reportText("strong", task.id + " · " + task.label),
          reportText("small", task.available ? task.how : "仅检查领奖 · " + task.how), progress);
        list.append(label);
        entries.set(task.id, {task, box, progress});
      }
      loaded = true;
      dirty = false;
      update();
      showSnapshot();
    }

    function markDirty() {
      dirty = true;
      message.classList.remove("error");
      message.textContent = "修改尚未保存";
      update();
    }

    async function sync(payload) {
      if (busy) return;
      busy = fields.disabled = read.disabled = true;
      message.classList.remove("error");
      message.textContent = payload ? "正在保存…" : "正在读取…";
      try {
        populate(await api("/api/guild-daily", payload ? "PUT" : "GET", payload));
        message.textContent = payload ? "已保存，已启用的账号下次运行时生效。" : "已读取共用计划";
      } catch (err) {
        message.classList.add("error");
        message.textContent = (payload ? "保存未确认，请重新读取核对。" : "读取失败。") + failure(err);
      } finally {
        busy = read.disabled = false;
        fields.disabled = !loaded;
      }
    }

    panel.ontoggle = () => { if (panel.open && !loaded) sync(); };
    fields.oninput = () => { markDirty(); if (snapshot?.rows) showSnapshot(); };
    async function groupStats(all) {
      if (busy || !current || query.disabled) return;
      const family = guildKey(accounts.get(current));
      if (!all && !family) return alert("当前账号未加入公会。");
      const target = all ? "全部账号" : "公会 " + family;
      const count = [...accounts.values()].filter(a => all || guildKey(a) === family).length;
      if (!confirm("查询" + target + "约 " + count + " 个账号的公会任务？只读进度，不执行任务或领奖。")) return;
      snapshot = null;
      for (const row of entries.values()) row.progress.textContent = "";
      status.textContent = "正在查询" + target + "…";
      busy = fields.disabled = read.disabled = true;
      try {
        const data = await api("/api/batch/actions/guild-daily-status?" + (all ? "scope=all" : "familyId=" + encodeURIComponent(family)), "POST");
        snapshot = {rows:data.results, target};
        showSnapshot();
      } catch (err) {
        status.classList.add("error");
        status.textContent = target + "查询失败，" + failure(err);
      } finally {
        busy = fields.disabled = read.disabled = false;
      }
    }
    byId("gd-family").onclick = () => groupStats(false);
    byId("gd-all").onclick = () => groupStats(true);
    read.onclick = () => { if (!dirty || confirm("放弃未保存的修改并重新读取？")) sync(); };
    byId("gd-clear").onclick = () => {
      for (const row of entries.values()) row.box.checked = false;
      markDirty();
    };
    save.onclick = () => {
      if (!threshold.reportValidity() || !spins.reportValidity()) return;
      const chosen = selected();
      const payload = {threshold: threshold.valueAsNumber, spins: spins.valueAsNumber, types: chosen.map(row => row.task.id)};
      const lines = ["应用到本主号下全部已开启自动公会日常的账号？",
        payload.threshold ? "今日累计消耗达到 " + payload.threshold + " 点后开始" : "不限今日累计能量",
        "额外 1 倍转盘上限 " + payload.spins + " 次"];
      for (const {task} of chosen) lines.push(task.label + " · " + task.how);
      if (payload.types.includes("3")) lines.push("允许每个启用账号在所属公会发言。");
      lines.push(chosen.length ? "所选操作可能消耗能量、金币或道具，确认保存？" : "全部取消主动执行，仅检查领奖，确认保存？");
      if (confirm(lines.join("\n"))) sync(payload);
    };
    query.onclick = async () => {
      const id = current;
      if (!id || busy || query.disabled) return;
      query.disabled = true;
      snapshot = null;
      for (const row of entries.values()) row.progress.textContent = "";
      status.classList.remove("error");
      status.textContent = "正在查询账号 " + id + "…";
      try {
        const {result} = await api(accountPath(id) + "/actions/guild-daily-status", "POST");
        if (!Array.isArray(result?.items)) throw new Error("missing");
        snapshot = {id, progress: result.progress, items: result.items};
        showSnapshot();
      } catch (err) {
        status.classList.add("error");
        status.textContent = "账号 " + id + " 查询失败，" + failure(err);
      } finally {
        query.disabled = false;
      }
    };
  }

  setupGuildPlan();

  function setupGuildJobs() {
    const panel = byId("guild-jobs");
    const body = byId("guild-body");
    const options = byId("guild-options");
    const include = byId("guild-owner");
    const apply = byId("guild-apply");
    const message = byId("guild-message");
    const controls = new Map();
    let roster = [], source, saving = false;

    for (const [name, title] of jobs) {
      const row = document.createElement("div");
      const detail = reportText("div", title);
      detail.append(reportText("small", schedules[name]));
      const count = document.createElement("span");
      const select = document.createElement("select");
      select.setAttribute("aria-label", title);
      select.add(new Option("不变", ""));
      select.add(new Option("开启", "on"));
      select.add(new Option("关闭", "off"));
      row.append(detail, count, select);
      byId("guild-tasks").append(row);
      controls.set(name, {select, count});
    }

    function preview() {
      const families = [...options.querySelectorAll(":checked")].map(el => el.value);
      const selected = roster.filter(a => families.includes(guildKey(a)) && (include.checked || a.id !== owner.id));
      const members = Object.fromEntries(selected.map(a => [a.id, {family_id: a.family_id, jobs: a.jobs || []}]));
      const patch = {}, changed = new Set(), lines = [];
      let changes = 0;
      for (const [name, {select, count}] of controls) {
        const active = a => (a.jobs || []).includes(name);
        count.textContent = selected.filter(active).length + "/" + selected.length + " 已开";
        select.classList.toggle("changed", !!select.value);
        if (!select.value) continue;
        const enabled = select.value === "on";
        patch[name] = enabled;
        const diff = selected.filter(a => active(a) !== enabled);
        if (!diff.length) continue;
        diff.forEach(a => changed.add(a.id));
        changes += diff.length;
        lines.push((enabled ? "开启" : "关闭") + jobs.get(name) + " · " + diff.length + " 个账号" +
          (enabled ? "（" + schedules[name] + "）" : ""));
      }
      const summary = families.length + " 个公会 · " + selected.length + " 个账号" +
        (members[owner.id] ? "（含主号）" : "（不含主号）");
      byId("guild-count").textContent = summary;
      byId("guild-all").textContent = families.length && families.length === options.children.length ? "取消全选" : "全选公会";
      message.classList.remove("error");
      message.textContent = changes ? "将修改 " + changed.size + " 个账号的 " + changes + " 个开关" :
        !selected.length ? "请选择有可配置账号的公会" : Object.keys(patch).length ? "所选任务已符合设置" : "请选择要开启或关闭的任务";
      apply.disabled = saving || !changes;
      return {payload: {families, include_owner: include.checked, members, jobs: patch},
        confirmText: [summary, "公会 " + families.join("、"), message.textContent, ...lines,
          "部分任务会立即执行或消耗道具，重启后仍会恢复。确认应用？"].join("\n")};
    }

    function chooseTasks(copy) {
      for (const [name, {select}] of controls) {
        select.value = copy && source.jobs?.includes(name) ? "on" : "";
      }
      preview();
    }

    body.onchange = preview;
    byId("guild-all").onclick = () => {
      const boxes = [...options.querySelectorAll("input")];
      const all = boxes.every(box => box.checked);
      for (const box of boxes) box.checked = !all;
      preview();
    };
    byId("guild-copy").onclick = () => chooseTasks(true);
    byId("guild-reset").onclick = () => chooseTasks(false);
    byId("guild-close").onclick = () => panel.close();
    panel.oncancel = event => { if (saving) event.preventDefault(); };

    apply.onclick = async () => {
      const {payload, confirmText} = preview();
      if (apply.disabled) return;
      let permissions = "";
      if (payload.jobs["guild-daily"]) {
        body.inert = apply.disabled = true;
        try { permissions = await guildPermissions(); } catch { return alert("无法读取共用计划，未修改。"); }
        finally { body.inert = apply.disabled = false; }
        if (!panel.open) return;
      }
      if (!confirm(permissions + confirmText)) return;
      saving = true;
      body.inert = apply.disabled = byId("guild-close").disabled = true;
      message.textContent = "正在保存…";
      try {
        const result = await api("/api/batch/jobs", "PUT", payload);
        revision++;
        for (const account of roster) {
          if (!payload.members[account.id]) continue;
          const active = new Set(account.jobs);
          for (const [name, enabled] of Object.entries(payload.jobs)) {
            if (enabled) active.add(name);
            else active.delete(name);
          }
          account.jobs = [...active];
          const cached = accounts.get(account.id);
          if (cached) cached.jobs = account.jobs;
        }
        renderStatus();
        refreshCurrent();
        chooseTasks(false);
        message.textContent = "已保存 " + result.changed_accounts + " 个账号的 " + result.changed_jobs + " 个开关，其余保持原样。";
      } catch (err) {
        body.hidden = true;
        message.classList.add("error");
        message.textContent = err.message === "409" ? "成员或任务状态已变化，未保存。请关闭后重新打开核对。" : failure(err) + "，请重新打开核对。";
      } finally {
        saving = false;
        body.inert = byId("guild-close").disabled = false;
      }
    };

    let version = 0;
    return async () => {
      const request = ++version;
      const id = current;
      apply.disabled = body.hidden = true;
      byId("guild-count").textContent = "";
      message.classList.remove("error");
      message.textContent = "正在读取公会和任务…";
      panel.showModal();
      try {
        const data = await api("/api/accounts");
        if (!panel.open || request !== version) return;
        roster = data.accounts;
        source = roster.find(a => a.id === id);
        if (!source) throw new Error("404");
        include.checked = false;
        const groups = new Map();
        for (const a of roster) {
          const key = guildKey(a);
          if (key) groups.set(key, (groups.get(key) || 0) + Number(a.id !== owner.id));
        }
        options.replaceChildren();
        for (const key of [...groups.keys()].sort((a,b) => Number(a)-Number(b))) {
          const label = document.createElement("label");
          const box = document.createElement("input");
          box.type = "checkbox";
          box.value = key;
          box.checked = key === guildKey(source);
          label.append(box, key + " · " + groups.get(key) + " 人" + (roster.some(a => a.id === owner.id && guildKey(a) === key) ? " + 主号" : ""));
          options.append(label);
        }
        byId("guild-copy").disabled = !source.jobs?.length;
        body.hidden = false;
        body.scrollTop = 0;
        chooseTasks(false);
      } catch (err) {
        if (request === version) message.textContent = failure(err);
      }
    };
  }

  const openGuildJobs = setupGuildJobs();
  workspace.addEventListener("click", async event => {
    const button = event.target.closest("button");
    if (!button || button.disabled || !current) return;
    if (button.id === "back-to-actions") {
      workspace.scrollIntoView({block:"start"});
      workspace.querySelector("nav [aria-current]").focus({preventScroll:true});
      return;
    }
    if (button.id === "guild-open") return openGuildJobs();
    if (button.hasAttribute("aria-controls")) {
      hideResult();
      for (const tab of workspace.querySelectorAll("nav button")) tab.removeAttribute("aria-current");
      button.setAttribute("aria-current", "page");
      for (const section of workspace.querySelectorAll("section")) section.hidden = section.id !== button.getAttribute("aria-controls");
      byId("scope-label").hidden = !byId("timers").hidden || !byId("records").hidden || !byId("coop").hidden;
      refreshLogs();
      resetScope();
      return;
    }
    const id = current;
    const account = accounts.get(id);
    const request = button.dataset.animal ? buildAnimal(button, account)
      : button.dataset.coop ? await buildCoop(button, account)
      : button.dataset.action ? buildAction(button, account) : await buildCommand(button, account);
    if (!request) return;
    const key = request.batch || request.coop ? "batch" : id;
    hideResult();
    pending.add(key);
    historyById.set(id, request.label + " · 正在执行…");
    renderStatus();
    try {
      const response = await api(request.path, request.method || "POST", request.payload);
      if (request.method === "DELETE") {
        listVersion++;
        accounts.delete(id);
        historyById.delete(id);
        if (id === current) select(owner.id);
        else renderList();
        byId("notice").textContent = "已删除账号 " + id;
        return;
      }
      if (request.batch && Array.isArray(response.results)) {
        for (const row of response.results) {
          const member = accounts.get(row.id);
          if (member) member.last_error = row.error || "";
        }
        renderList();
      }
      if (detailReports.has(button.dataset.action)) {
        const rows = request.batch ? response.results : [{id, result: request.method === "GET" ? response : response.result}];
        historyById.set(id, detailReport(button.dataset.action, request.label, rows));
        if (current === id && !button.closest("section").hidden) {
          renderStatus();
          byId("output").scrollIntoView({block: "start"});
        }
        return;
      }
      let message;
      if (button.dataset.action === "guild-sign-status") {
        message = signAttendance(request.batch ? response.results : [{id, result:response.result}]);
      } else if (request.animal) {
        message = animalMessage(request.animal, response);
        if (["apply","repull"].includes(request.animal)) await load();
      } else if (request.coop) {
        message = summarize(response.result ?? response);
      } else if (request.batch) {
        message = summarizeBatch(response.results, button.dataset.action);
        if (button.dataset.action === "pull-animals") {
          message = (response.fill_leader ? "主账号补位已启用" : "严格按原规则") + "\n" + message;
        }
      } else if (button.dataset.action) {
        message = dailyActions.has(button.dataset.action)
          ? summarizeDaily([response], button.dataset.action) : summarize(response.result);
      } else {
        if (response.id !== id) throw new Error();
        accounts.set(id, response);
        if (id === current && request.payload?.pull_rows != null) byId("pull-rows").value = response.pull_rows;
        renderList();
        message = "请求已处理";
      }
      historyById.set(id, request.label + "\n" + message);
    } catch (err) {
      if (request.animal && request.animal !== "repull") animalStatus(failure(err), true);
      historyById.set(id, request.label + " · " + failure(err));
    } finally {
      pending.delete(key);
      if (!signal.aborted && id === current && !detailReports.has(button.dataset.action)) {
        const report = historyById.get(id);
        if (typeof report === "string" && byId("results").getBoundingClientRect().top > innerHeight - 100) {
          byId("response-title").textContent = report.split("\n")[0];
          resultLink.hidden = false;
          resultTimer = setTimeout(hideResult, 9000);
        }
      }
      revision++;
      renderStatus();
      refreshCurrent();
      refreshLogs();
    }
  });

  byId("search").oninput = () => {
    searchCollapsed.clear();
    accountList.scrollTop = 0;
    renderList();
  };
  // A filter change should not reset a partially filled action form. Read
  // status fields for known accounts only and discard stale list snapshots.
  let filterVersion = 0;
  setupFilter("account-filters", async () => {
    byId("search").oninput();
    const version = ++filterVersion;
    const roster = listVersion;
    const before = revision;
    if (filterView("account-filters") === "all" || !accounts.size) return;
    try {
      const data = await api("/api/accounts");
      if (version !== filterVersion || roster !== listVersion || before !== revision) return;
      for (const account of data.accounts || []) {
        const member = accounts.get(account.id);
        if (member) Object.assign(member, {queued:account.queued, busy:account.busy, last_error:account.last_error});
      }
      renderList();
    } catch (err) {
      if (version === filterVersion && roster === listVersion && !signal.aborted)
        byId("notice").textContent = "刷新失败，显示上次结果";
    }
  });
  byId("quantity").oninput = () => {
    byId("target_score").disabled = byId("quantity").valueAsNumber > 0;
  };
  byId("reload").onclick = load;
  scope.onchange = updateScope;
  byId("add").onclick = () => dialog.showModal();
  byId("cancel").onclick = () => dialog.close();
  dialog.onclose = () => {
    addForm.reset();
    byId("login-error").textContent = "";
  };
  addForm.onsubmit = async event => {
    event.preventDefault();
    const payload = Object.fromEntries(new FormData(addForm));
    addForm.elements.password.value = "";
    for (const control of addForm.elements) control.disabled = true;
    dialog.oncancel = event => event.preventDefault();
    byId("login-error").textContent = "正在登录…";
    try {
      const account = await api("/api/accounts", "POST", payload);
      listVersion++;
      accounts.set(account.id, account);
      byId("search").value = "";
      byId("account-filters").querySelector('[data-view="all"]').click();
      dialog.close();
      chooseAccount(account.id);
    } catch (err) {
      byId("login-error").textContent = err.message === "409"
        ? "该账号已归属其他主账号或本身是主账号，无法绑定。" : failure(err);
    } finally {
      for (const control of addForm.elements) control.disabled = false;
      dialog.oncancel = null;
    }
  };

  load();
  const currentTimer = setInterval(refreshCurrent, 5000);
  const logsTimer = setInterval(refreshLogs, 5000);
  signal.addEventListener("abort", () => {
    clearInterval(currentTimer);
    clearInterval(logsTimer);
    accounts.clear();
    historyById.clear();
    pending.clear();
    addForm.reset();
    for (const panel of root.querySelectorAll("dialog[open]")) panel.close();
  });
  document.addEventListener("visibilitychange", refreshCurrent, {signal});
  document.addEventListener("visibilitychange", refreshLogs, {signal});

  // Settings are shared within one owner. Only expose the activity and team keys accepted by the service.
  function setupSettings() {
    const labels = {
      auto_steam_help:"蒸箱自动添柴，消耗名下好友柴火",
      auto_boss_priority:"打龙按旧版优先名单分组，单龙五炮限优先组",
      auto_online_pet:"定时在线检查切换至 3 号宠物",
      auto_mining_after_prize:"打龙领奖后补领挖矿积分",

      piece_donors:"拼图供料账号 ID，逗号分隔", material_donors:"活动供料账号 ID，逗号分隔", boss_helpers:"周六打龙助手 ID，逗号分隔",
      piece_limit:"自动补片单号上限（1–90）",auto_draw_target:"普通自动转盘每日能量目标，公会额度优先",
      auto_material_exchange:"自动日常兑换时由名单好友补料",
      auto_pet_upgrade:"自动转盘前升级已有宠物",
      auto_pet_draw:"自动转盘前不足四只时抽宠一次",
      auto_pet_active:"自动转盘前激活宠物，消耗零食",
      auto_box_help:"自动转盘低能量时助力好友礼盒",
      auto_draw_events:"自动转盘时处理攻击与偷取",
      auto_sign_draw:"非周日自动签到后执行任务转盘，默认目标 300 点，公会额度优先",
      auto_saturday_boss:"周六零点签到后在活动公会召唤龙并消耗助手炮弹",
      auto_boss_single:"打龙助战前追加单龙五炮，消耗炮弹",
      auto_boss_late:"自动打龙改为晚间 21 和 23 点",

      auto_beach_help: "每天 04:05 全部账号海滩互助并领取 VIP 能量和铲子（含主号和配置的外部受助目标）",
      auto_sign_help: "自动签到后参与账号海滩互助并领取 VIP 能量和铲子（含配置的外部受助目标）",
      auto_sign_shop: "自动签到时购买公会商品（消耗公会币）", auto_sign_upgrade: "自动签到时升级转盘（消耗材料）",
      active_name: "主要活动", active_name2: "第二活动", active_end_time: "主要活动结束时间", piece_end_time: "拼图结束时间",
      daily_beach_energy: "每日海滩兑换能量", daily_steam_energy: "每日汤圆兑换能量", setPieceUse10: "允许使用通用碎片",
      active_family_id: "活动公会 ID", friendGiftFamily: "赠送公会 ID", throw_dice_familys: "骰子活动公会 ID",
      firewood_out_user_ids: "外部添柴账号 ID", beachHelpUids: "海滩互助账号 ID", outbeachneedhelps: "外部海滩受助账号 ID",
      beachUidList: "海滩账号 ID", friendGiftUids: "赠送账号 ID",
      ...Object.fromEntries(bossGroups.map((key, i) => [key, "打龙第 " + (i + 1) + " 组"])),
    };
    const choices = {
      auto_steam_help:["0","1"],
      auto_boss_priority:["0","1"],
      auto_online_pet:["0","1"],
      auto_mining_after_prize:["0","1"],
      auto_material_exchange:["0","1"],
      auto_pet_upgrade:["0","1"],
      auto_pet_draw:["0","1"],
      auto_pet_active:["0","1"],
      auto_box_help:["0","1"],
      auto_draw_events:["0","1"],
      auto_sign_draw:["0","1"],
      auto_saturday_boss:["0","1"],
      auto_boss_single:["0","1"],auto_boss_late:["0","1"],
      active_name: ["骰子活动", "海滩活动", "汤圆活动", "水果大亨"],
      active_name2: ["小岛寻宝", "糖果树"],
      setPieceUse10: ["0", "1"], auto_beach_help: ["0", "1"], auto_sign_help: ["0", "1"], auto_sign_shop: ["0", "1"], auto_sign_upgrade: ["0", "1"],
    };
    const panel = byId("settings-dialog");
    const form = byId("settings-form");
    const fields = byId("settings-fields");
    const search = byId("settings-search");
    const status = byId("settings-status");
    const save = byId("settings-save");
    const reload = byId("settings-reload");
    const close = byId("settings-close");
    const edits = new Map();
    const controls = new Map();
    let saving = false;
    let version = 0;

    function fieldFor(key, value) {
      const input = document.createElement(choices[key] ? "select" : "input");
      input.name = key;
      if (choices[key]) {
        input.add(new Option("未设置", ""));
        for (const option of choices[key]) {
          const title = key === "setPieceUse10" || key.startsWith("auto_") ? (option === "1" ? "允许" : "不允许") : option;
          input.add(new Option(title, option));
        }
        if (value && !choices[key].includes(value)) input.add(new Option(value + "（旧值）", value));
      } else {
        input.maxLength = ["material_donors","piece_donors","boss_helpers"].includes(key) ? 1600 : 800;
        if (key.endsWith("_time")) {
          input.placeholder = "YYYY-MM-DD HH:MM:SS";
          input.pattern = "[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}";
          input.title = "服务本地时间，格式为 YYYY-MM-DD HH:MM:SS";
        } else if (key.endsWith("_energy") || key === "auto_draw_target" || key === "piece_limit") {
          input.placeholder = "非负整数";
          input.inputMode = "numeric";
          input.pattern = "[0-9]+";
        } else if (["active_family_id","friendGiftFamily"].includes(key)) {
          input.placeholder = "公会 ID";
          input.inputMode = "numeric";
          input.pattern = "[1-9][0-9]*";
        } else {
          input.placeholder = "多个 ID 用逗号分隔";
          input.pattern = "[1-9][0-9]*(\\s*[,，]\\s*[1-9][0-9]*)*";
        }
      }
      input.value = value;
      const row = document.createElement("label");
      const title = document.createElement("span");
      const caption = document.createElement("small");
      caption.textContent = key;
      title.append(labels[key], caption);
      row.append(title, input);
      controls.set(key, input);
      input.oninput = () => {
        const changed = input.value.trim() !== value;
        row.toggleAttribute("data-edited", changed);
        if (changed) edits.set(key, input.value.trim());
        else edits.delete(key);
        save.disabled = !edits.size;
        status.textContent = edits.size ? edits.size + " 项待保存" : "没有修改";
      };
      return row;
    }

    function show(values, message) {
      controls.clear();
      edits.clear();
      fields.replaceChildren();
      for (const key of Object.keys(labels)) {
        if (typeof values[key] === "string") fields.append(fieldFor(key, values[key]));
      }
      save.disabled = true;
      search.value = "";
      status.textContent = controls.size ? message + "，共 " + controls.size + " 项" : "未取得可编辑的设置";
    }

    async function readSettings() {
      if (edits.size && !confirm("放弃当前修改并重新读取？")) return;
      const request = ++version;
      save.disabled = reload.disabled = true;
      controls.clear();
      edits.clear();
      fields.replaceChildren();
      status.textContent = "正在读取主账号设置…";
      try {
        const values = await api("/api/settings");
        if (request === version) show(values, "已读取");
      } catch (err) {
        if (request === version) status.textContent = "设置读取失败，" + failure(err);
      } finally {
        if (request === version) reload.disabled = false;
      }
    }

    function requestClose() {
      if (saving || (edits.size && !confirm("放弃未保存的设置修改？"))) return;
      version++;
      edits.clear();
      panel.close();
    }

    byId("settings-open").onclick = () => { panel.showModal(); readSettings(); };
    panel.oncancel = event => { event.preventDefault(); requestClose(); };
    close.onclick = requestClose;
    reload.onclick = readSettings;
    search.oninput = () => {
      const query = search.value.trim().toLowerCase();
      for (const row of fields.children) {
        row.hidden = !row.firstElementChild.textContent.toLowerCase().includes(query);
      }
    };

    // Validate changed fields only. Legacy rows can contain stale values.
    form.noValidate = true;
    form.onsubmit = async event => {
      event.preventDefault();
      if (saving || !edits.size) return;
      const lines = [];
      for (const [key, value] of edits) {
        const input = controls.get(key);
        if (!input.checkValidity()) {
          search.value = "";
          search.oninput();
          input.reportValidity();
          return;
        }
        lines.push(labels[key] + "　" + (input.selectedOptions?.[0]?.textContent || value || "清空"));
      }
      if (!confirm("更新当前主账号配置，已开启的自动任务会使用新配置。\n" + lines.join("\n") + "\n确认保存？")) return;
      saving = save.disabled = close.disabled = reload.disabled = true;
      for (const input of controls.values()) input.disabled = true;
      status.textContent = "正在保存并核对…";
      let written = false;
      try {
        await api("/api/settings", "PUT", Object.fromEntries(edits));
        written = true;
        const values = await api("/api/settings");
        for (const [key, value] of edits) {
          const expected = !value ? "" : key.endsWith("_energy") ? String(Number(value))
            : [...new Set(value.split(/[,，]/).map(part => part.trim()))].join(",");
          if (values[key] !== expected) throw new Error("mismatch");
        }
        show(values, "保存并核对成功");
      } catch (err) {
        status.textContent = written ? "已提交，回读核对失败。请重新读取后检查。" : "保存失败，" + failure(err);
      } finally {
        saving = close.disabled = reload.disabled = false;
        for (const input of controls.values()) input.disabled = false;
        save.disabled = !edits.size;
      }
    };
  }
  setupSettings();
}
