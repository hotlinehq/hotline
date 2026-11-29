# Rebuilds the views of lineage.json, the one place the lineage is written down:
#   lineage.html  the interactive page (open it from disk, no server needed)
#   fields.md     the same, one table per message, which GitHub shows
#   openlineage.json  the same, as an OpenLineage run event
# Run it after changing lineage.json:  python3 build.py
import json, pathlib, subprocess, sys

here = pathlib.Path(__file__).parent
d = json.load(open(here / 'lineage.json'))

# The page: the data goes inside it, so it opens from disk.
tag = '<script id="data" type="application/json">'
page = (here / 'lineage.html').read_text()
start = page.index(tag) + len(tag)
end = page.index('</script>', start)
(here / 'lineage.html').write_text(page[:start] + json.dumps(d).replace('</', '<\\/') + page[end:])

# The tables.
parts = {p['id']: p for p in d['parts']}
sources = {s['id']: s for s in d['sources']}
cell = lambda s: str(s).replace('|', '\\|').replace('\n', ' ')
out = ['# Every field the proxy sends, and where it comes from', '',
       f'Made by `build.py` from [lineage.json](lineage.json); do not edit by hand. Read from the code at commit `{d["commit"]}`.',
       'The interactive version, where a click on a field lights up its path: [lineage.html](lineage.html), opened from a clone.', '',
       'For each field: an example value, the part of the proxy that writes it (file and function), and the data it comes from. Examples are made up but follow the formats in [otel-export.md](../../otel-export.md) and [proxy-ledger.md](../../proxy-ledger.md).', '']
out.append('Messages: ' + ', '.join(f'[{m["label"]}](#{m["id"]})' for m in d['messages']))
out.append('')
for m in d['messages']:
    out += [f'<a id="{m["id"]}"></a>', f'## {m["label"]}', '', f'Event: `{m["event"]}`. {len(m["fields"])} fields.', '',
            '| Field | Example | Made by | Comes from | How |', '|---|---|---|---|---|']
    for f in m['fields']:
        p = parts[f['part']]
        out.append(f'| `{cell(f["name"])}` | `{cell(f["ex"])}` | {cell(p["label"])} (`{cell(p["file"])}`) | '
                   f'{cell(", ".join(sources[s]["label"] for s in f["from"]))} | {cell(f["how"])} |')
    out.append('')
(here / 'fields.md').write_text('\n'.join(out))

# The OpenLineage export.
subprocess.run([sys.executable, '-I', str(here / 'openlineage.py')], check=True)
