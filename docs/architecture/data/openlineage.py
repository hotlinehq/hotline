# Writes lineage.json as one OpenLineage run event, with the column lineage facet,
# so a standard lineage tool can read it. Input datasets are the source groups,
# output datasets the OpenTelemetry messages, and each field lists the inputs it is made from.
import json, pathlib, uuid
here = pathlib.Path(__file__).parent
d = json.load(open(here / 'lineage.json'))
NS = 'hotline-proxy'
SL = 'https://openlineage.io/spec/facets/1-2-0/ColumnLineageDatasetFacet.json'
group = {s['id']: s['group'] for s in d['sources']}
parts = {p['id']: p for p in d['parts']}
inputs = [{'namespace': NS, 'name': g, 'facets': {'schema': {
    '_producer': NS, '_schemaURL': 'https://openlineage.io/spec/facets/1-1-1/SchemaDatasetFacet.json',
    'fields': [{'name': s['id'], 'description': s['label']} for s in d['sources'] if s['group'] == g]}}} for g in d['groups']]
outputs = []
for m in [m for m in d['messages'] if not m.get('fileOnly')]:
    r = m['label'] + ' (' + m['event'] + ')'
    fields = {}
    for f in m['fields']:
        p = parts[f['part']]
        fields[f['name']] = {'inputFields': [{'namespace': NS, 'name': group[s], 'field': s,
            'transformations': [{'type': 'DIRECT' if f['how'].startswith('copied') else 'INDIRECT',
                                 'description': f['how'] + ' (' + p['label'] + ', ' + p['file'] + ')'}]} for s in f['from']]}
    outputs.append({'namespace': NS, 'name': r, 'facets': {'columnLineage': {'_producer': NS, '_schemaURL': SL, 'fields': fields}}})
event = {'eventType': 'COMPLETE', 'eventTime': '2026-11-27T00:00:00Z', 'producer': NS,
         'schemaURL': 'https://openlineage.io/spec/2-0-2/OpenLineage.json#/$defs/RunEvent',
         'run': {'runId': str(uuid.uuid5(uuid.NAMESPACE_URL, NS + d['commit']))},
         'job': {'namespace': NS, 'name': 'hotline-proxy@' + d['commit']}, 'inputs': inputs, 'outputs': outputs}
json.dump(event, open(here / 'openlineage.json', 'w'), indent=1)
