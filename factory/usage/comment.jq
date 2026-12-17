def secs: if . == null then "" elif . >= 3600 then "\(. / 3600 * 10 | floor / 10)h" else "\(. / 60 | round)m" end;
def k: if . == null or . == 0 then "" elif . >= 1000000 then "\(. / 100000 | round / 10)M" else "\(. / 1000 | round)k" end;
def costn: if type == "string" then (ltrimstr("$") | split(" ")[0] | tonumber? // null) else . end;
(.until | fromdateiso8601? // (.[0:19] + "Z" | fromdateiso8601)) as $end
| [.rows[] | . + {cost: (.cost | costn)}] as $rows
| [$rows[] | select((.at[0:19] + "Z" | fromdateiso8601) > $end - 86400)] as $day
| [
    "**Usage: \(.name)**, 24h to \(.until[0:16])Z",
    "",
    "| vendor | runs | wall | tokens out | cost eq |",
    "|---|---|---|---|---|",
    ($day | group_by(.vendor)[] | "| \(.[0].vendor) | \(length) | \(map(.seconds // 0) | add | secs) | \(map(.out // 0) | add | k) | \(map(.cost // 0) | add | if . > 0 then "$\(. * 100 | round / 100)" else "" end) |"),
    "",
    (if $dash != "" then "Dashboard: \($dash)" else empty end),
    (if (.notes | length) > 0 then "Notes: " + (.notes | join("; ")) else empty end),
    "",
    "Rows for the last 48h (the dashboard keeps the newest copy of each run):",
    "```json",
    ({name, since, until, rows: [$rows[] | {at, vendor, role, ticket, pr, id, seconds, in, out, cached, steps, cost, url, result: ((.result // "") | tostring | .[0:80])} | with_entries(select(.value != null and .value != ""))]} | tojson),
    "```"
  ] | join("\n")
