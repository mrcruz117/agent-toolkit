def costn: if type == "string" then (ltrimstr("$") | split(" ")[0] | tonumber? // null) else . end;
[.rows[] | . + {cost: (.cost | costn)}] as $rows
| [
    (if $img != "" then "![usage](\($img))", "" else empty end),
    "+++ Raw data",
    "```json",
    ({name, since, until, rows: [$rows[] | {at, vendor, role, ticket, pr, id, seconds, in, out, cached, steps, cost, url, result: ((.result // "") | tostring | .[0:80])} | with_entries(select(.value != null and .value != ""))]} | tojson),
    "```",
    "+++"
  ] | join("\n")
