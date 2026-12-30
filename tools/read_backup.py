"""Read literal mysqldump VALUES only. Never execute SQL from a backup."""
import collections
import json
import re
import sys
from pathlib import Path

VALUE = re.compile(r"NULL|-?\d+|'(?:[^'\\]|\\.|'')*'")
ESCAPES = {"0":"\0", "n":"\n", "r":"\r", "t":"\t", "b":"\b", "Z":"\x1a"}


def require(test):
    if not test:
        raise ValueError("Unsupported dump layout")


def parse_values(text, width):
    i = 0
    while True:
        require(text[i] == "(")
        row = []
        for col in range(width):
            match = VALUE.match(text, i + 1)
            require(match is not None)
            raw = match.group()
            if raw.startswith("'"):
                raw = re.sub(r"\\(.)|''", lambda m: ESCAPES.get(m[1], m[1]) if m[1] else "'", raw[1:-1])
            elif raw == "NULL":
                raw = None
            row.append(raw)
            i = match.end()
            require(text[i] == (")" if col == width - 1 else ","))
        yield row
        i += 1
        if text[i:] == ";":
            return
        require(text[i] == ",")
        i += 1


def load(path):
    tables = {"tokens": [], "config": [], "boss_list": []}
    columns = {}
    name = None
    with Path(path).open(encoding="utf-8") as source:
        for line in source:
            if line.startswith("CREATE TABLE "):
                name = re.match(r"CREATE TABLE `(\w+)`",line)[1]
                require(name in tables and name not in columns)
                columns[name] = []
            elif name and line.startswith("  `"):
                columns[name].append(line.split("`")[1])
            elif line.startswith(") ENGINE"):
                name = None
            elif line.startswith("INSERT "):
                prefix = re.match(r"INSERT INTO `(\w+)` VALUES ",line)
                require(prefix is not None and prefix[1] in tables)
                table = prefix[1]
                cols = columns[table]
                for row in parse_values(line[prefix.end():].strip(), len(cols)):
                    tables[table].append(dict(zip(cols,row)))
    for rows in tables.values():
        require(len(rows) == len({row["id"] for row in rows}))
    require(tables["tokens"])
    return tables


if __name__ == "__main__":
    data = load(sys.argv[1])
    if sys.argv[2:] == ["--pipe"] and not sys.stdout.isatty():
        json.dump(data, sys.stdout, ensure_ascii=False)
    else:
        print({name:len(rows) for name, rows in data.items()})
        records = data["tokens"]
        for key in ("state","is_show"):
            print(key, collections.Counter(r[key] for r in records))
        print("max proxy length",max(len(r["proxy_addr"] or "") for r in records))
        print("standard server",collections.Counter((r["serverURL"] or "").rstrip("/")=="https://s147.11h5.com" for r in records))
        print("empty server",sum(not r["serverURL"] for r in records))
        print("config keys", [re.sub(r"\d{4,}", "…", r["conf_key"]) for r in data["config"]])
