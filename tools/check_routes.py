"""Compare actual console controls and Go registrations without issuing game commands."""
import re
from pathlib import Path

root = Path(__file__).resolve().parents[1]
def read(name):
    return (root / name).read_text(encoding="utf-8")

html = read("web/index.html")
js = read("web/console.js")
actions = set(re.findall(r'case "([a-z-]+)":',read("internal/httpapi/actions.go")))
buttons = set(re.findall(r'data-action="([^"]+)"',html))
assert actions == buttons, actions ^ buttons
api = read("internal/httpapi/server.go")
tasks = set(re.findall(r'case "([a-z-]+)":',api.split("func (s *Server) repeatJob")[1].split("func (s *Server) runAction")[0]))
controls = set(re.findall(r'\["([a-z-]+)",',js.split("const jobs = new Map(")[1].split("]);")[0]))
assert tasks == controls, tasks ^ controls
described = set(re.findall(r'"([a-z-]+)":', js.split("const schedules = {")[1].split("};")[0]))
assert tasks == described, tasks ^ described
jobs = read("internal/httpapi/jobs.go")
timed = re.findall(r'"([a-z-]+)":', jobs.split("var dailySlots = ")[1].split("func untilNext")[0])
timed += re.findall(r'"([a-z-]+)":', jobs.split("var intervals = ")[1].split("func (s *Server) scheduledTasks")[0])
assert set(timed) == tasks and len(timed) == len(tasks), set(timed) ^ tasks
ids = re.findall(r'\bid="([^"]+)"',html)
assert len(ids)==len(set(ids))
for group in re.findall(r'data-params="([^"]+)"',html):
    for spec in group.split():
        assert spec.split("=")[-1] in ids,spec
for name in re.findall(r'byId\("([^"]+)"\)',js):
    assert name in ids,name
legacy = read("internal/httpapi/legacy.go").split("var legacyActions")[1].split("func (s *Server) legacyAdd")[0]
aliases = dict(re.findall(r'"(\w+)":\s*"([^"]+)"',legacy))
assert set(aliases.values()) <= actions
print(f"{len(actions)} actions, {len(tasks)} schedules, {len(aliases)} legacy action aliases")

operations = read("internal/httpapi/operations.go")
coop = dict(re.findall(r'"(\w+)":\s*"([a-z-]+)"', operations.split("func (s *Server) settings")[0]))
buttons = set(re.findall(r'data-coop="([^"]+)"', html))
coop_routes=set(coop.values()) | set(re.findall(r'case "([a-z-]+)":',operations.split("switch name {")[-1]))
assert buttons == coop_routes, buttons ^ coop_routes
print(f"{len(buttons)} cooperative actions")

members = read("internal/httpapi/member.go").split("var memberActions")[1].split("}")[0]
member_actions = set(re.findall(r'"(\w+)"', members))
assert member_actions and member_actions <= aliases.keys()
print(f"{len(member_actions)} secondary game aliases")

# Every configurable behavior must have an editable label in the console.
settings = read("internal/store/settings.go").split("var eventSettings = ")[1].split("func choices")[0]
keys = set(re.findall(r'"([a-zA-Z0-9_]+)"\s*:', settings))
settings_ui = js.split("function setupSettings()")[1]
labels = set(re.findall(r'\b([a-zA-Z_]\w*)\s*:',settings_ui.split("const labels = {")[1].split("const choices = {")[0]))
groups = set(re.findall(r'"(\w+)"',js.split("const bossGroups = [")[1].split("]")[0]))
assert keys == labels | groups, keys ^ (labels | groups)
switches = set(re.findall(r'"(\w+)":\s*choices\("0", "1"\)',settings))
selectors = set(re.findall(r'(\w+):\s*\["0",\s*"1"\]',settings_ui.split("const choices = {")[1].split("};")[0]))
assert switches == selectors, switches ^ selectors
print(f"{len(keys)} settings, {len(switches)} switches")
