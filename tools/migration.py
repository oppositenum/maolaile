"""Build the route index from the original Go entrypoint and current registrations."""
import re
import sys
from pathlib import Path
from check_routes import aliases, coop, read, root, member_actions

source = Path(sys.argv[1]).read_text()
paths = dict.fromkeys(re.findall(r'^\s*http.HandleFunc\("(/[^"]*)"', source, re.M))
handlers = "\n".join(read("internal/httpapi/" + name + ".go")
                     for name in ("legacy", "compat_reports", "operations", "server"))
direct = set(re.findall(r'"GET (/[^"]+)"', handlers))
pages = set(re.findall(r'"(/\w+\.html)"', handlers)) | {"/police.html"}
rows = []
missing = []
for path in paths:
    if not path.strip('/').strip():
        continue
    name = path[1:]
    if name in aliases:
        result = f'动作 `{aliases[name]}`'
    elif name in coop:
        result = f'协作 `{coop[name]}`'
    elif path in pages:
        result = '打开新版管理台'
    elif path == '/getAllTokens':
        result = '仅账号目录，无凭据'
    elif path in direct:
        result = '专用处理函数'
    else:
        missing.append(path)
        result = '未提供同名入口'
    rows.append(f'| `{path}` | {result} |')
print(len(rows), 'original routes, unmatched', missing)
header = f"""# 旧服务路由对照

旧 main.go 显式注册的非根路径去重后共 {len(rows)} 个。新版有 {len(rows)-len(missing)} 个同名入口，另有 {len(missing)} 个未提供。网页地址统一打开管理台。该统计只检查注册关系，行为差异见 [功能核对](OTHER_AUDIT.md)。

在项目根目录使用 `python3 tools/migration.py "$OLD_PROJECT/main.go"` 重新生成。

| 旧地址 | 当前处理 |
| --- | --- |
"""
(root / "MIGRATION.md").write_text(header + '\n'.join(rows) + '\n')

secondary = re.findall(r'mux.HandleFunc\("\^"\+pre\+"(/(?:pub|usr)/\w+)', source)
secondary.append("/adm/status")
special = {"/pub/login":"POST，使用当前游戏账号登录", "/usr/logout":"POST，退出当前浏览器会话",
           "/usr/getAllTokens":"当前主账号的账号编号及名称", "/usr/searchFamily":"对方公会名称、编号、刷新时间和双方动物统计 JSON",
           "/usr/setPullRows":"拉取行设置", "/adm/status":"当前主账号的任务及队列统计"}
with (root / "MIGRATION.md").open("a") as f:
    f.write("\n## 旧版第二监听端口\n\n现统一挂载在管理台端口，管理请求需登录并携带 X-Owner-ID。按当前主账号限定范围。\n\n| 旧地址 | 当前处理 |\n| --- | --- |\n")
    for path in secondary:
        name = path.rsplit("/", 1)[-1]
        target = special.get(path, "未提供")
        if name in member_actions:
            target = f"动作 `{aliases[name]}`"
        f.write(f"| `{path}` | {target} |\n")

# Keep only quoted Go literals, excluding commented examples and commented calls.
literal = re.compile(r'//[^\n]*|/\*.*?\*/|`[^`]*`|"(?:\\.|[^"\\])*"|\'(?:\\.|[^\'\\])*\'', re.S)
def tokens(text):
    return [m.group() for m in literal.finditer(text) if m.group()[0] in '"`']

old_literals = tokens(source)
commands = set()
for i, value in enumerate(old_literals):
    commands.update(re.findall(r'[?&]cmd=([a-zA-Z][a-zA-Z0-9_]*)', value))
    if value == '"cmd"' and i + 1 < len(old_literals):
        candidate = old_literals[i+1][1:-1]
        if re.fullmatch('[a-zA-Z][a-zA-Z0-9_]*', candidate):
            commands.add(candidate)
current = {t[1:-1] for p in (root / "internal").rglob("*.go")
           if not p.name.endswith("_test.go") for t in tokens(p.read_text())}
gaps = sorted(commands - current)
notes = {
    "cancelFamilyDonate": "拼图，取消旧请求",
    "requestFamilyDonate": "拼图，公会请求",
    "responseFamilyDonate": "拼图，公会成员响应",
    "recvFamilyDonate": "拼图，接收捐赠",
    "getFamilyDonateList": "checkPiece 辅助函数，未发现直接调用该函数的入口",
    "drawCompanion": "任务转盘前凑齐宠物，新版只提供已有宠物的可选升级",
    "sendBeachItem": "日常兑换，好友赠送海滩材料",
    "sendRiceCake": "日常兑换，好友赠送汤圆材料",
    "getApplyList": "旧版 CommonReqH 读取好友申请",
    "confirmFriend": "旧版 CommonReqH 中的好友确认",
    "deleteMail": "未发现有效调用，旧调用已注释",
    "applyFriend": "未发现有效调用",
    "recvFriendEnergy": "未发现有效调用，另有一键好友能量",
}
with (root / "MIGRATION.md").open("a") as f:
    f.write(f"\n## 游戏命令静态对照\n\n旧文件中扫描到 {len(commands)} 个命令候选，"
            f"其中 {len(gaps)} 个在新版 internal 的非测试源码中没有同名字符串。"
            "仅扫描网址参数和 cmd 字符串相邻的字面量，动态拼接和不可达代码需人工核对。"
            "同名字符串不能证明调用路径、参数、消耗或结果一致。\n\n| 命令 | 复核说明 |\n| --- | --- |\n")
    for cmd in gaps:
        f.write(f"| `{cmd}` | {notes.get(cmd, '待核对')} |\n")
print(f"{len(commands)} command candidates, unmatched {gaps}")
