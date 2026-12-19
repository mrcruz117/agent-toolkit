def costn: if type == "string" then (ltrimstr("$") | split(" ")[0] | tonumber? // null) else . end;
def slim: {at, vendor, role, ticket, pr, id, seconds, in, out, cached, steps, cost, url, result: ((.result // "") | tostring | .[0:80])} | with_entries(select(.value != null and .value != ""));
# Linear rejects comments past about 64 KB, so keep the newest rows that fit.
. as $doc | [.rows[] | . + {cost: (.cost | costn)} | slim] | sort_by(.at) | reverse as $all
| ($all | tojson | length) as $size
| (if $size > 60000 then ($all | length) * 60000 / $size * 0.95 | floor else ($all | length) end) as $n
| [
    (if $img != "" then "![usage](\($img))", "" else empty end),
    (if $n < ($all | length) then "Raw data trimmed to the newest \($n) of \($all | length) runs to fit Linear's comment limit.", "" else empty end),
    "+++ Raw data",
    "```json",
    ($doc | {name, since, until} + {rows: $all[0:$n]} | tojson),
    "```",
    "+++"
  ] | join("\n")
