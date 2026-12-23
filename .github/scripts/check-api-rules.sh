#!/usr/bin/env bash
# check-api-rules.sh fails when the control plane's code generator writes code
# for an OpenAPI file with a rule its templates do not know. It must stop
# instead, or the rule would be left unchecked with nobody told. Each case
# changes one place of a file the generator takes, and names what the
# generator must say. The work files stay in .api-rules/, which git ignores.
#   OAPI_CODEGEN names a built generator; without it, one is installed there.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
mkdir -p .api-rules
work=$PWD/.api-rules
cd src/hotline-control-plane
generator=${OAPI_CODEGEN:-$work/oapi-codegen}
if [ -z "${OAPI_CODEGEN:-}" ]; then
  # The Makefile alone says which version.
  GOBIN=$work go install "$(grep -o -m1 'github.com/oapi-codegen/[^ ]*@v[0-9.]*' ../../Makefile)"
fi

generate() {
  "$generator" -config internal/operation/oapi-codegen.yaml -package sampleapi -o "$work/out.go" "$work/openapi.yaml" >"$work/said" 2>&1
}

sample=$(<internal/operation/sampleapi/openapi.yaml)
echo "$sample" >"$work/openapi.yaml"
if ! generate; then
  echo "the generator refuses the sample file itself:"
  head -c 600 "$work/said"
  exit 1
fi

failed=0
# refuses <what the generator says> <text of the sample file> <text in its place>
refuses() {
  if [[ $sample != *"$2"* ]]; then
    echo "the sample file no longer holds: $2"
    failed=1
    return
  fi
  echo "${sample/"$2"/"$3"}" >"$work/openapi.yaml"
  if generate; then
    echo "the generator takes a file with: $3"
    failed=1
  elif ! grep -qF -- "$1" "$work/said"; then
    echo "the generator does not say \"$1\" for: $3"
    head -c 600 "$work/said"
    echo
    failed=1
  fi
}

rule="a rule of a request that the readers in package operation do not check"
text="sku: { type: string }"
number="quantity: { type: integer, minimum: 1"
for more in "const: tea" "const: ''" "default: tea" "default: ''" "readOnly: true" "nullable: true" \
  "contentEncoding: base64" "contentMediaType: text/html" "if: { minLength: 1 }" "not: { maxLength: 1 }" \
  "oneOf: [{ minLength: 1 }]" "anyOf: [{ minLength: 1 }]" "allOf: [{ minLength: 1 }]" "\$dynamicRef: '#a'"; do
  refuses "$rule" "$text" "sku: { type: string, $more }"
done
for more in "multipleOf: 2" "exclusiveMinimum: 0" "exclusiveMaximum: 9" "const: 0" "default: 0"; do
  refuses "$rule" "$number" "quantity: { type: integer, $more"
done
refuses "$rule" "gift: { type: boolean }" "gift: { type: boolean, const: false }"
refuses "$rule" "gift: { type: boolean }" "gift: { type: boolean, default: false }"
for more in "uniqueItems: true" "prefixItems: [{ type: string }]" "contains: { type: string }" "unevaluatedItems: false"; do
  refuses "$rule" "maxItems: 2" "$more"
done
for more in "minProperties: 1" "patternProperties: { a: { type: string } }" \
  "propertyNames: { maxLength: 9 }" "dependentRequired: { sku: [quantity] }" \
  "dependentSchemas: { sku: { required: [quantity] } }"; do
  refuses "$rule" "required: [sku, quantity]" "$more"
done
refuses "$rule" "maxProperties: 2" "minProperties: 1"
refuses "maxProperties in a request is for an object of any names" "required: [sku, quantity]" "maxProperties: 1"
refuses "maxProperties in a request is for an object of any names" "maxItems: 2" "maxProperties: 2"
for more in "{ type: integer }" "{ type: string, format: uuid }" "{ type: string, enum: [a] }" "{ \$ref: '#/components/schemas/OrderStatus' }"; do
  refuses "an object of any names in a request holds texts" "additionalProperties: { type: string, maxLength: 5 }" "additionalProperties: $more"
done
anything=$'type: object\n      additionalProperties: true'
refuses "an object in a request says nothing of additionalProperties" "$anything" $'type: object\n      additionalProperties: false'
refuses "maxProperties in a request is for an object of any names" "$anything" "$anything"$'\n      maxProperties: 3'
refuses "$rule" "$anything" "$anything"$'\n      minProperties: 1'
refuses "$rule" "{ type: string, maxLength: 5 }" "{ type: string, default: a }"
refuses "or a misspelt one" "$text" "sku: { type: string, maxlength: 3 }"
refuses "an enum or a format in a request has no other rule" "shopId, in: path, required: true, schema: { type: string, format: uuid" \
  "shopId, in: path, required: true, schema: { type: string, format: uuid, maxLength: 9"

format="the formats in a request are uuid and date-time"
refuses "$format" "sku: { type: string }" "sku: { type: string, format: email }"
refuses "a format in a request is of a text" "quantity: { type: integer" "quantity: { type: integer, format: int32"

kind="a request holds text, integers, booleans, arrays and named objects only"
refuses "$kind" "sku: { type: string }" "sku: { type: number }"
refuses "$kind" "sku: { type: string }" "sku: { type: [string, 'null'] }"
refuses "$kind" "sku: { type: string }" "sku: { type: object }"

refuses "an enum in a request needs a name of its own" "sku: { type: string }" "sku: { type: string, enum: [tea] }"
refuses "an enum in a request is of texts" "quantity: { type: integer" "quantity: { type: integer, enum: [1, 2]"
refuses "an object in a request requires a field it does not have" "required: [sku, quantity]" "required: [sku, quantity, colour]"
for more in "false" "true" "{ type: string }"; do
  refuses "an object in a request says nothing of additionalProperties" "required: [sku, quantity]" \
    $'required: [sku, quantity]\n      additionalProperties: '"$more"
done
refuses "a body is application/json" $'required: true\n        content:\n          application/json:' \
  $'required: true\n        content:\n          text/plain:'
refuses "a body is application/json" $'description: The order.\n          content:\n            application/json:' \
  $'description: The order.\n          content:\n            application/vnd.order+json:'
file="{ type: string, format: binary, maxLength: 10 }"
for other in "{ type: string, format: binary }" "{ type: string, maxLength: 10 }" "{ type: integer, format: binary, maxLength: 10 }" \
  "{ type: string, format: binary, maxLength: 10, minLength: 1 }" "{ type: string, format: binary, maxLength: 10, minimum: 1 }" \
  "{ type: string, format: binary, maxLength: 10, writeOnly: true }"; do
  refuses "a file is of type string and format binary" "$file" "$other"
done
refuses "a file is required: true" $'required: true\n        content:\n          application/octet-stream' $'content:\n          application/octet-stream'
refuses "$rule" "$file" "{ type: string, format: binary, maxLength: 10, contentMediaType: text/html }"
refuses "or a misspelt one" "$file" "{ type: string, format: binary, maxLength: 10, minlength: 1 }"
refuses "a request has one kind of body" "$file" "$file"$'\n          application/json:\n            schema: { $ref: \'#/components/schemas/NewOrder\' }'
for more in "{ token: [] }" "{ session: [], token: [] }" "{ session: [] }, { token: [] }" "{}, { session: [] }" "{}"; do
  refuses "security is [], the session, alone or with the organization, or that and then the apiKey" "security: [{ session: [] }]" "security: [$more]"
done
refuses "a session needs one role at most" "session: [owner]" "session: [owner, clerk]"
both="security: [{ session: [clerk], organization: [] }, { apiKey: ['shops:write'] }]"
for more in "{ apiKey: ['shops:write'] }" "{ apiKey: ['shops:write'] }, { session: [clerk] }" "{ session: [clerk] }, {}" \
  "{ session: [clerk], apiKey: ['shops:write'] }" "{ session: [clerk] }, { apiKey: ['shops:write'] }, { apiKey: ['shops:read'] }"; do
  refuses "security is [], the session, alone or with the organization, or that and then the apiKey" "$both" "security: [$more]"
done
for more in "{ session: [], organization: [] }" "{ organization: [] }" "{ session: [clerk], organization: [clerk] }"; do
  refuses "an organization needs a session with a role, and has no role of its own" "$both" "security: [$more]"
done
refuses "an API key needs one capability" "$both" "security: [{ session: [clerk] }, { apiKey: [] }]"
refuses "an API key needs one capability" "$both" "security: [{ session: [clerk] }, { apiKey: ['shops:read', 'shops:write'] }]"
refuses "every operation has a security of its own" "      security: []" ""
refuses "a parameter is in the path, the query or a header" "name: dryRun, in: query" "name: dryRun, in: querystring"
refuses "allowEmptyValue is not generated" "name: dryRun, in: query" "name: dryRun, in: query, allowEmptyValue: true"
refuses "Go does not keep the Host header with the others" "name: Idempotency-Key" "name: Host"
refuses "cookies are not generated yet" "name: dryRun, in: query" "name: dryRun, in: cookie"

gone="'204': { description: It is gone. }"
refuses "every operation needs a default reply" \
  "$gone"$'\n        default: { $ref: \'#/components/responses/Problem\' }' "$gone"
for status in 200 202 2XX 404; do
  refuses "a reply without a body is a 204" "$gone" "'$status': { description: It is gone. }"
done
refuses "a reply with a body is a 200, 201 or 202" "'201':" "'204':"
refuses "the default reply is application/problem+json" "application/problem+json:" "text/plain:"
refuses "an operation has one reply besides its default" \
  "$gone" "$gone"$'\n        \'202\': { description: Later., content: { application/json: { schema: { $ref: \'#/components/schemas/Order\' } } } }'
refuses "the only header of a reply is Set-Cookie" \
  "$gone" "'204': { description: It is gone., headers: { Etag: { schema: { type: string } } } }"
refuses "a reply with a cookie is a 204" "description: The orders." \
  $'description: The orders.\n          headers: { Set-Cookie: { schema: { type: string } } }'
refuses "the default reply has no header" "description: What went wrong, as RFC 9457 has it." \
  $'description: What went wrong, as RFC 9457 has it.\n      headers: { Set-Cookie: { schema: { type: string } } }'
refuses "an object inside an object needs a name of its own" \
  "createdAt: { type: string, format: date-time }" "createdAt: { type: object, properties: { day: { type: string } } }"
exit "$failed"
