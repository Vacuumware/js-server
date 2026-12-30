#!/bin/sh
# screenshot.sh - build jss, run it on a temporary database seeded with example
# data, and take 390x844 phone screenshots of the status page in light and dark.
#
# Usage:
#   tools/screenshot.sh            inside a gm check step (uses GM_ARTIFACTS_DIR)
#   tools/screenshot.sh <dir>      anywhere else; PNGs go into <dir>
#
# Output: status-light.png and status-dark.png. Inside a gm check step they are
# also copied to the run's artifacts directory (the parent of GM_ARTIFACTS_DIR)
# as status-<mode>-<step folder>.png, e.g. status-light-screenshot-r1-a1.png,
# where the later review steps and the web page can find them.
#
# Exit status: 0 when both PNGs were written, non-zero otherwise.
# The server is always stopped and the temporary files removed on exit.
set -eu

die() { echo "screenshot.sh: $*" >&2; exit 1; }

if [ "$#" -ge 1 ]; then
  outdir=$1
  publish=""
elif [ -n "${GM_ARTIFACTS_DIR:-}" ]; then
  outdir=$GM_ARTIFACTS_DIR
  publish=$(dirname "$GM_ARTIFACTS_DIR")
  tag=$(basename "$GM_ARTIFACTS_DIR")
else
  die "give an output directory or run inside a gm check step (GM_ARTIFACTS_DIR)"
fi
mkdir -p "$outdir"

chrome=""
for c in "$HOME"/.cache/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux64/chrome-headless-shell; do
  [ -x "$c" ] && chrome=$c
done
[ -n "$chrome" ] || die "chrome-headless-shell not found under $HOME/.cache/ms-playwright/"

work=$(mktemp -d)
server=""
cleanup() {
  if [ -n "$server" ]; then
    kill -TERM -- "-$server" 2>/dev/null || kill -TERM "$server" 2>/dev/null || true
    wait "$server" 2>/dev/null || true
  fi
  rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

if [ -d ./cmd/jss ]; then pkg=./cmd/jss; else pkg=.; fi
CGO_ENABLED=0 go build -o "$work/jss" "$pkg" || die "go build failed"

# Modules: popover and report load; legacy-notice is enabled and then removed;
# "Report Old.js" has an invalid name and is skipped.
mkdir -p "$work/modules"
printf '/* popover */\n' > "$work/modules/popover.js"
printf '/* report */\n' > "$work/modules/report.js"
printf '/* legacy */\n' > "$work/modules/legacy-notice.js"
printf '/* old */\n' > "$work/modules/Report Old.js"

freeport() { python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()'; }
pub=$(freeport)
st=$(freeport)
db="$work/js-server.db"
jss() { "$work/jss" "$@" --db "$db"; }

export TZ=Africa/Johannesburg
setsid "$work/jss" up --db "$db" --modules-dir "$work/modules" \
  --public-addr "127.0.0.1:$pub" --status-addr "127.0.0.1:$st" \
  --public-url https://js.example.com >"$work/server.log" 2>&1 < /dev/null &
server=$!

i=0
until curl -s -o /dev/null --max-time 2 "http://127.0.0.1:$st/"; do
  i=$((i + 1))
  if [ "$i" -ge 100 ] || ! kill -0 "$server" 2>/dev/null; then
    cat "$work/server.log" >&2
    die "jss did not answer on the status listener"
  fi
  sleep 0.2
done

# Sites and switches through the CLI, as the operator would.
jss site add barbershops --origin https://barbershops.co.za --origin https://www.barbershops.co.za
jss site add printshops --origin https://printshops.co.za
jss site add bakeries --origin https://bakeries.co.za --origin https://www.bakeries.co.za
jss site add florists
jss module enable barbershops report
jss module enable printshops report
jss module enable printshops legacy-notice
jss module enable bakeries popover
jss module enable bakeries report
rm "$work/modules/legacy-notice.js"
jss reload >/dev/null || true

# Submissions straight into SQLite: the public route's rate limits and token
# age would make 62 real posts slow. Times are spread over the last three days.
python3 - "$db" <<'EOF' || die "seeding submissions failed"
import datetime, json, sqlite3, sys
sites = {
    "barbershops": ["https://barbershops.co.za", "https://www.barbershops.co.za"],
    "printshops": ["https://printshops.co.za"],
    "bakeries": ["https://bakeries.co.za", "https://www.bakeries.co.za"],
}
plan = ["barbershops"] * 21 + ["printshops"] * 19 + ["bakeries"] * 22
reasons = ["closed permanently", "moved", "wrong phone"]
now = datetime.datetime.now(datetime.timezone.utc)
con = sqlite3.connect(sys.argv[1], timeout=5)
with con:
    for n, site in enumerate(plan, start=1):
        t = now - datetime.timedelta(minutes=39 * (len(plan) - n + 1))
        data = {"listing": "%s-%04d" % (site[:2], (n * 37) % 1000), "reason": reasons[n % 3]}
        data["note"] = "The shop is boarded up." if n % 7 == 0 else ""
        data["contact"] = ""
        if n == len(plan) - 1:
            data["note"] = "Wrong number <b>again</b>\u202e"
        row = (site, "report", sites[site][n % len(sites[site])],
               t.strftime("%Y-%m-%dT%H:%M:%S.") + "%03dZ" % (t.microsecond // 1000),
               json.dumps(data, separators=(",", ":")))
        con.execute("INSERT INTO submissions (site, module, origin, received_at, data) VALUES (?, ?, ?, ?, ?)", row)
con.close()
EOF
sleep 2

shot() { # mode, extra chrome flags
  out="$outdir/status-$1.png"
  rm -f "$out"
  shift_mode=$1
  shift
  "$chrome" --no-sandbox --disable-gpu --hide-scrollbars \
    --user-data-dir="$work/profile-$shift_mode" \
    --window-size=390,844 --virtual-time-budget=3000 "$@" \
    --screenshot="$out" "http://127.0.0.1:$st/" >"$work/chrome.log" 2>&1 || { cat "$work/chrome.log" >&2; die "chrome-headless-shell failed"; }
  python3 - "$out" <<'EOF' || die "$out is not a 390x844 PNG"
import struct, sys
d = open(sys.argv[1], "rb").read(24)
ok = d[:8] == b"\x89PNG\r\n\x1a\n" and struct.unpack(">II", d[16:24]) == (390, 844)
sys.exit(0 if ok else 1)
EOF
  if [ -n "$publish" ]; then
    cp "$out" "$publish/status-$shift_mode-$tag.png"
  fi
}

shot light
shot dark --blink-settings=preferredColorScheme=0
echo "screenshot.sh: wrote $outdir/status-light.png and $outdir/status-dark.png"
