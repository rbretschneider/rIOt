#!/bin/bash -p
# rIOt agent installer for macOS (AGENT-UPDATE-001).
#
# One script for a fresh install, the one-time move from the old layout
# (/usr/local/bin/riot-agent) and a later launcher upgrade. It is published
# with every release. The release workflow stamps the version and the launcher
# hashes into it, and signs it. A copy that was not stamped refuses to run.
#
# Run it from a folder of your own, as root, with a file path (not piped):
#
#   sudo /bin/bash ./install-macos.sh --server https://riot.example:7331 --key-file ./key.txt
#
# Parameters:
#   --server URL              rIOt server (required for a fresh install only)
#   --key-file FILE           file with the registration key (first line)
#   --bootstrap-key-file FILE file with the enrollment key (first line)
#   --fingerprint F           server certificate pin
#   --asset-dir DIR           use files already downloaded (same checks)
#   --key K, --bootstrap-key K  same as the file forms; visible in the process
#                             list of this machine, so prefer the file forms
#
# Exit codes: 0 done or nothing to do; 1 failed, former state restored;
# 2 usage, missing input or rights; 3 verification failed; 4 unsafe folder;
# 6 older version refused; 7 failed and the restore is incomplete.

# Safe environment before anything else runs (SEC-002).
PATH=/usr/bin:/bin:/usr/sbin:/sbin
export PATH
LC_ALL=C
export LC_ALL
umask 077
unset TMPDIR CDPATH CURL_HOME ENV BASH_ENV IFS
set -u

# Stamped by the release workflow (stamp-installers.sh).
STAMP_VERSION='@@RIOT_VERSION@@'
STAMP_SHA256_AMD64='@@SHA256_LAUNCHER_DARWIN_AMD64@@'
STAMP_SHA256_ARM64='@@SHA256_LAUNCHER_DARWIN_ARM64@@'

RELEASE_BASE='https://github.com/rbretschneider/rIOt/releases/download'
SCRIPT_ASSET='install-macos.sh'
LABEL='com.riot.agent'
PLIST='/Library/LaunchDaemons/com.riot.agent.plist'

BIN_DIR='/opt/riot/bin'
LAUNCHER="$BIN_DIR/riot-launcher"
LAUNCHER_PREV="$BIN_DIR/riot-launcher.previous"
AGENT="$BIN_DIR/riot-agent"
STATE_DIR='/var/lib/riot/launcher'
BACKUP_DIR='/var/lib/riot/install-backup'
CONF_DIR='/etc/riot'
CONF_FILE='/etc/riot/agent.yaml'
LOG_DIR='/var/log/riot'
OLD_AGENT='/usr/local/bin/riot-agent'
TEMP_ROOT='/private/var/root'

# The whole run normally ends within 15 minutes (NFR-006; a hung system tool can add a few minutes): downloads together 150 seconds,
# the idle wait 2 minutes, the healthy wait 2 minutes, the trial wait 7 minutes
# (longer than the 5 minute confirmation plus a rollback). Nothing is changed
# unless the time left covers the waits after the change.
OVERALL_SECONDS=900
DOWNLOAD_BUDGET_SECONDS=150
IDLE_BUDGET_SECONDS=120
WAIT_TRIAL_SECONDS=420
WAIT_HEALTHY_SECONDS=120

TMP_DIR=''
START_TIME=0
DOWNLOAD_START=0
CASE=''
HAD_PLIST=0
LAUNCHER_HEALTHY=0
SERVER=''
KEY=''
BOOTSTRAP_KEY=''
FINGERPRINT=''
ASSET_DIR=''
SCRIPT_FILE=''
ARCH=''
STAMP_SHA256=''

say()  { printf '==> %s\n' "$*"; }
warn() { printf 'WARNING: %s\n' "$*" >&2; }
die()  { local code="$1"; shift; printf 'ERROR: %s\n' "$*" >&2; exit "$code"; }

# The critical section starts at save_backup: from then on EVERY way out of the
# script except the two exceptions below goes through restore_former, at the one
# exit point on_exit, and keeps its own exit code (4 for an unsafe folder).
# Exceptions: NO_RESTORE=1 ("uninstalled" during the install, and a failed trial
# after a healthy launcher upgrade).
CRITICAL=0
NO_RESTORE=0
ENTRY_TOUCHED=0
LAUNCHER_SAVED=0
CONF_CREATED=0
WAIT_PID=''

cleanup() {
    if [ -n "$TMP_DIR" ] && [ -d "$TMP_DIR" ] && [ ! -L "$TMP_DIR" ]; then
        rm -rf "$TMP_DIR"
    fi
}

# The single exit point.
on_exit() {
    local rc=$?
    trap - EXIT
    if [ -n "$WAIT_PID" ]; then kill "$WAIT_PID" 2>/dev/null || true; fi
    if [ "$CRITICAL" = 1 ] && [ "$rc" != 0 ] && [ "$NO_RESTORE" = 0 ]; then
        CRITICAL=0
        say "Putting the former state back"
        if restore_former "$CASE"; then
            printf 'ERROR: The installation failed. The former state is restored.\n' >&2
        else
            manual_step
            rc=7
        fi
    fi
    cleanup
    exit "$rc"
}

# enter_critical: from here a dropped session must not leave the agent stopped.
enter_critical() {
    CRITICAL=1
    trap '' HUP
    trap 'exit 130' INT
    trap 'exit 143' TERM
}

usage() {
    sed -n '2,/^# Exit codes/p' "$0" | sed 's/^# \{0,1\}//' | sed '$d'
}

# ---------------------------------------------------------------- inputs

# check_value NAME VALUE: nothing that could add a line or break out of a
# quoted YAML value (SEC-008).
# whole_match VALUE REGEX: the WHOLE value must match; a value with a line feed
# never does (grep would test each line alone).
whole_match() {
    case "$1" in
        *$'\n'*) return 1 ;;
    esac
    printf '%s' "$1" | grep -Eq "$2"
}

check_value() {
    local name="$1" value="$2" graph
    graph=$(printf '%s' "$value" | tr -cd '[:graph:]' | wc -c | tr -d ' ')
    if [ "$graph" != "${#value}" ]; then
        die 2 "$name contains a space, control or non-ASCII character."
    fi
    case "$value" in
        *\"*|*\'*|*\\*) die 2 "$name contains a quote or a backslash." ;;
    esac
}

# read_secret_file NAME FILE: first line of a regular file, never a link.
read_secret_file() {
    local name="$1" file="$2" line size
    if [ ! -f "$file" ] || [ -L "$file" ]; then
        die 2 "$name: $file is not a regular file."
    fi
    size=$(wc -c < "$file" | tr -d ' ')
    if [ "$size" -gt 4096 ]; then
        die 2 "$name: $file is larger than 4096 bytes."
    fi
    line=''
    IFS= read -r line < "$file" || true
    line=${line%$'\r'}
    if [ -z "$line" ]; then
        die 2 "$name: $file is empty."
    fi
    printf '%s' "$line"
}

parse_args() {
    local key_file='' bootstrap_file=''
    while [ $# -gt 0 ]; do
        case "$1" in
            --server)             [ $# -ge 2 ] || die 2 "--server needs a value."; SERVER="$2"; shift 2 ;;
            --key)                [ $# -ge 2 ] || die 2 "--key needs a value."; KEY="$2"; shift 2 ;;
            --bootstrap-key)      [ $# -ge 2 ] || die 2 "--bootstrap-key needs a value."; BOOTSTRAP_KEY="$2"; shift 2 ;;
            --key-file)           [ $# -ge 2 ] || die 2 "--key-file needs a value."; key_file="$2"; shift 2 ;;
            --bootstrap-key-file) [ $# -ge 2 ] || die 2 "--bootstrap-key-file needs a value."; bootstrap_file="$2"; shift 2 ;;
            --fingerprint)        [ $# -ge 2 ] || die 2 "--fingerprint needs a value."; FINGERPRINT="$2"; shift 2 ;;
            --asset-dir)          [ $# -ge 2 ] || die 2 "--asset-dir needs a value."; ASSET_DIR="$2"; shift 2 ;;
            -h|--help)            usage; exit 0 ;;
            *)                    die 2 "Unknown parameter: $1 (see --help)." ;;
        esac
    done
    # die inside $(...) ends only the subshell, so the status is checked here.
    if [ -n "$key_file" ]; then KEY=$(read_secret_file '--key-file' "$key_file") || exit 2; fi
    if [ -n "$bootstrap_file" ]; then BOOTSTRAP_KEY=$(read_secret_file '--bootstrap-key-file' "$bootstrap_file") || exit 2; fi
    if [ -n "$SERVER" ]; then check_value '--server' "$SERVER"; fi
    if [ -n "$KEY" ]; then check_value 'the registration key' "$KEY"; fi
    if [ -n "$BOOTSTRAP_KEY" ]; then check_value 'the bootstrap key' "$BOOTSTRAP_KEY"; fi
    if [ -n "$FINGERPRINT" ]; then check_value '--fingerprint' "$FINGERPRINT"; fi
    if [ -n "$SERVER" ]; then
        case "$SERVER" in
            http://?*|https://?*) ;;
            *) die 2 "--server must start with http:// or https://." ;;
        esac
    fi
}

# ---------------------------------------------------------------- stamps

require_stamp() {
    whole_match "$STAMP_VERSION" '^[0-9]+\.[0-9]+\.[0-9]+$' \
        || die 2 "This script was not stamped by a release (version). Download install-macos.sh from the release page."
    whole_match "$STAMP_SHA256_AMD64" '^[0-9a-f]{64}$' \
        || die 2 "This script was not stamped by a release (launcher hash). Download install-macos.sh from the release page."
    whole_match "$STAMP_SHA256_ARM64" '^[0-9a-f]{64}$' \
        || die 2 "This script was not stamped by a release (launcher hash). Download install-macos.sh from the release page."
}

require_script_file() {
    SCRIPT_FILE="$0"
    if [ ! -f "$SCRIPT_FILE" ]; then
        die 2 "This script must run from a file, not from a pipe. Download it, then run: sudo /bin/bash ./install-macos.sh"
    fi
    case "$SCRIPT_FILE" in
        /*) ;;
        *) SCRIPT_FILE="$PWD/$SCRIPT_FILE" ;;
    esac
}

detect_arch() {
    local machine arm
    machine=$(uname -m)
    case "$machine" in
        arm64) ARCH='arm64' ;;
        x86_64)
            ARCH='amd64'
            arm=$(/usr/sbin/sysctl -n hw.optional.arm64 2>/dev/null || echo 0)
            if [ "$arm" = "1" ]; then ARCH='arm64'; fi
            ;;
        *) die 2 "Unsupported architecture: $machine" ;;
    esac
    if [ "$ARCH" = 'arm64' ]; then STAMP_SHA256="$STAMP_SHA256_ARM64"; else STAMP_SHA256="$STAMP_SHA256_AMD64"; fi
}

# ---------------------------------------------------------------- helpers

sha256_of() {
    local out
    out=$(/usr/bin/shasum -a 256 "$1") || return 1
    printf '%s' "${out%% *}"
}

# listed_hash ASSET: the one entry of checksums.txt for exactly this name.
listed_hash() {
    local asset="$1" lines count
    lines=$(awk -v n="$asset" '$2 == n || $2 == "*" n { print $1 }' "$TMP_DIR/checksums.txt")
    count=$(printf '%s\n' "$lines" | grep -c . || true)
    [ "$count" = "1" ] || return 1
    whole_match "$lines" '^[0-9a-f]{64}$' || return 1
    printf '%s' "$lines"
}

# version_part VERSION INDEX
version_part() {
    printf '%s' "$1" | cut -d. -f"$2"
}

# version_greater A B: true when A is newer than B.
version_greater() {
    local i a b
    for i in 1 2 3; do
        a=$(version_part "$1" "$i")
        b=$(version_part "$2" "$i")
        # Parts are validated digits; strip leading zeros for the comparison.
        a=$((10#$a)); b=$((10#$b))
        if [ "$a" -gt "$b" ]; then return 0; fi
        if [ "$a" -lt "$b" ]; then return 1; fi
    done
    return 1
}

# embedded_version FILE: asks the launcher; prints x.y.z or nothing.
embedded_version() {
    local out
    out=$("$TMP_DIR/riot-launcher" version --agent "$1" 2>/dev/null) || return 0
    printf '%s' "$out" | grep -Eo '[0-9]+\.[0-9]+\.[0-9]+' | head -n 1 || true
}

# ---------------------------------------------------------------- temp folder

prepare_temp() {
    local old suffix
    # Leftovers of killed runs (SEC-003).
    for old in "$TEMP_ROOT"/riot-install.*; do
        if [ -d "$old" ] && [ ! -L "$old" ]; then rm -rf "$old"; fi
    done
    suffix=$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')
    [ -n "$suffix" ] || die 1 "Could not create a random name."
    TMP_DIR="$TEMP_ROOT/riot-install.$suffix"
    if [ -e "$TMP_DIR" ] || [ -L "$TMP_DIR" ]; then
        TMP_DIR=''
        die 1 "The private work folder already exists."
    fi
    mkdir -m 700 "$TMP_DIR" || { TMP_DIR=''; die 1 "Could not create the private work folder."; }
}

copy_asset() {
    local name="$1"
    if [ ! -f "$ASSET_DIR/$name" ] || [ -L "$ASSET_DIR/$name" ]; then
        die 2 "$ASSET_DIR/$name is missing or not a regular file."
    fi
    cp "$ASSET_DIR/$name" "$TMP_DIR/$name" || die 1 "Could not copy $name."
}

# seconds_since_start: whole seconds since the script began.
seconds_since_start() { printf '%s' "$(( $(/bin/date +%s) - START_TIME ))"; }

fetch_asset() {
    local name="$1" max="$2" left
    left=$(( DOWNLOAD_BUDGET_SECONDS - ( $(/bin/date +%s) - DOWNLOAD_START ) ))
    if [ "$left" -lt 5 ]; then die 3 "The downloads took longer than $((DOWNLOAD_BUDGET_SECONDS / 60)) minutes together."; fi
    /usr/bin/curl -q --proto '=https' --proto-redir '=https' --tlsv1.2 -fsSL \
        --connect-timeout 30 --max-time "$left" --max-filesize "$max" \
        -o "$TMP_DIR/$name" "$RELEASE_BASE/v$STAMP_VERSION/$name" \
        || die 3 "Could not download $name from release v$STAMP_VERSION."
}

obtain_assets() {
    local name
    DOWNLOAD_START=$(/bin/date +%s)
    for name in "riot-launcher-darwin-$ARCH" "riot-agent-darwin-$ARCH" checksums.txt checksums.txt.sig; do
        if [ -n "$ASSET_DIR" ]; then
            copy_asset "$name"
        else
            case "$name" in
                checksums.txt*) fetch_asset "$name" 1048576 ;;
                *)              fetch_asset "$name" 67108864 ;;
            esac
        fi
    done
}

verify_downloads() {
    local actual
    actual=$(sha256_of "$TMP_DIR/riot-launcher-darwin-$ARCH") || die 3 "Could not hash the launcher."
    if [ "$actual" != "$STAMP_SHA256" ]; then
        die 3 "The launcher does not match the hash stamped into this script. Nothing was changed."
    fi
    # Same bytes under a short name; verify still reads the asset name below.
    cp "$TMP_DIR/riot-launcher-darwin-$ARCH" "$TMP_DIR/riot-launcher" || die 1 "Could not copy the launcher."
    chmod 700 "$TMP_DIR/riot-launcher" "$TMP_DIR/riot-launcher-darwin-$ARCH"
    if ! "$TMP_DIR/riot-launcher" verify --dir "$TMP_DIR" \
        --agent-asset "riot-agent-darwin-$ARCH" \
        --launcher-asset "riot-launcher-darwin-$ARCH" \
        --script-file "$SCRIPT_FILE" --script-asset "$SCRIPT_ASSET"; then
        die 3 "Verification against the signed checksum list failed. Nothing was changed."
    fi
}

# The launcher was renamed above; stage and verify look for the asset names, so
# keep a second name for the installed copy.
agent_asset() { printf 'riot-agent-darwin-%s' "$ARCH"; }

# ---------------------------------------------------------------- folders

unsafe_folder() {
    local named=''
    printf '%s\n' "$1" >&2
    cat >&2 <<'MSG'

A folder or file that the agent is loaded from can be changed by someone other
than root. Nothing was changed, and this script never repairs it.
To look at the item named above, run:   /bin/ls -lde <path>
Fix the owner and permissions yourself, or move the folder out of the way
(for example: sudo /bin/mv <path> <path>.old), then run this script again.
MSG
    # One of our own folders: print the matching commands. Look at the item first.
    named=$(printf '%s\n' "$1" | grep -Eo '/(opt/riot|var/lib/riot|etc/riot|var/log/riot|usr/local/bin/riot-agent)[^[:space:]:"]*' | head -n 1) || true
    if [ -n "$named" ]; then
        printf '\n%s\n' "The item is one of the agent's own folders. After you have looked at it" >&2
        printf '%s\n' "(/bin/ls -lde \"$named\") and know that everything in it is yours, run:" >&2
        printf '  sudo /usr/sbin/chown root:wheel "%s"\n' "$named" >&2
        printf '  sudo /bin/chmod -N "%s"\n' "$named" >&2
        printf '  sudo /bin/chmod go-w "%s"\n' "$named" >&2
        printf '%s\n' "Then run this script again." >&2
    fi
    exit 4
}

run_check() {
    local out rc
    if [ "${1:-}" = '--before-install' ]; then
        if out=$("$TMP_DIR/riot-launcher" check --before-install 2>&1); then rc=0; else rc=$?; fi
    else
        if out=$("$TMP_DIR/riot-launcher" check 2>&1); then rc=0; else rc=$?; fi
    fi
    if [ "$rc" = "0" ]; then return 0; fi
    if [ "$rc" = "4" ]; then unsafe_folder "$out"; fi
    printf '%s\n' "$out" >&2
    die 1 "The folder check failed (exit $rc)."
}

# make_dir MODE PATH: created with its final mode and owner. A folder that
# appears in between is an error, never reused (SEC-001).
make_dir() {
    local mode="$1" path="$2"
    if [ -e "$path" ] || [ -L "$path" ]; then
        return 0
    fi
    mkdir -m "$mode" "$path" || die 1 "Could not create $path (it may have appeared in the meantime)."
    chown root:wheel "$path" || die 1 "Could not set the owner of $path."
}

create_folders() {
    make_dir 755 /opt
    make_dir 755 /opt/riot
    make_dir 755 "$BIN_DIR"
    make_dir 755 /var/lib
    make_dir 700 /var/lib/riot
    make_dir 700 "$STATE_DIR"
    make_dir 755 "$LOG_DIR"
    make_dir 700 "$CONF_DIR"
}

# ---------------------------------------------------------------- start entry

entry_loaded() { /bin/launchctl print "system/$LABEL" >/dev/null 2>&1; }

entry_stop() {
    local i
    if entry_loaded; then
        /bin/launchctl bootout "system/$LABEL" >/dev/null 2>&1 || true
        for i in $(seq 1 45); do
            if ! entry_loaded; then return 0; fi
            sleep 1
        done
        return 1
    fi
    return 0
}

# bootstrap right after bootout can fail for a moment ("Operation already in
# progress", error 5 or 37): try up to 5 times, 2 seconds apart.
entry_start() {
    local attempt
    /bin/launchctl enable "system/$LABEL" >/dev/null 2>&1 || true
    for attempt in 1 2 3 4 5; do
        if entry_loaded; then return 0; fi
        if /bin/launchctl bootstrap system "$PLIST"; then return 0; fi
        if [ "$attempt" != 5 ]; then sleep 2; fi
    done
    return 1
}

# write_plist TARGET
write_plist() {
    local target="$1"
    cat > "$target" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>$LABEL</string>
    <key>UserName</key>
    <string>root</string>
    <key>ProgramArguments</key>
    <array>
        <string>$LAUNCHER</string>
        <string>run</string>
    </array>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <true/>
    <key>ThrottleInterval</key>
    <integer>10</integer>
    <key>ExitTimeOut</key>
    <integer>30</integer>
    <key>StandardOutPath</key>
    <string>/dev/null</string>
    <key>StandardErrorPath</key>
    <string>/dev/null</string>
</dict>
</plist>
EOF
    chmod 644 "$target"
    chown root:wheel "$target"
    /usr/bin/plutil -lint "$target" >/dev/null
}

# install_plist: write beside, then rename, so a power loss leaves the old or
# the new entry and never a partial one.
install_plist() {
    local new="$PLIST.new"
    rm -f "$new"
    write_plist "$new" || { rm -f "$new"; return 1; }
    mv -f "$new" "$PLIST"
}

# ---------------------------------------------------------------- config

write_config() {
    local tmp="$CONF_FILE.new" key_line='' pin_line='' boot_line=''
    if [ -n "$KEY" ]; then key_line="
  api_key: \"$KEY\""; fi
    if [ -n "$FINGERPRINT" ]; then pin_line="
  server_cert_pin: \"$FINGERPRINT\""; fi
    if [ -n "$BOOTSTRAP_KEY" ]; then boot_line="
  bootstrap_key: \"$BOOTSTRAP_KEY\""; fi
    rm -f "$tmp"
    # umask 077: the file exists with mode 0600 from its first byte.
    cat > "$tmp" <<EOF
server:
  url: "$SERVER"
  tls_verify: true${key_line}${pin_line}${boot_line}

agent:
  poll_interval: 60
  heartbeat_interval: 15

collectors:
  enabled:
    - system
    - cpu
    - memory
    - disk
    - network
    - os_info
    - updates
    - services
    - processes
    - security

commands:
  allow_reboot: false
  allow_shutdown: false
  allow_patching: false

host_terminal:
  enabled: false

docker:
  enabled: "false"
EOF
    chown root:wheel "$tmp"
    mv -f "$tmp" "$CONF_FILE"
}

# ---------------------------------------------------------------- undo

remove_new_layout() {
    rm -f "$LAUNCHER" "$LAUNCHER_PREV" "$AGENT" "$AGENT.previous" "$AGENT.new" "$LAUNCHER.new" 2>/dev/null || true
    rm -rf "$STATE_DIR" 2>/dev/null || true
    rmdir "$BIN_DIR" /opt/riot 2>/dev/null || true
}

manual_step() {
    cat >&2 <<EOF

The restore did not complete. To finish it by hand:
  1. sudo /bin/launchctl bootout system/$LABEL
  2. put the saved entry back:  sudo /bin/cp $BACKUP_DIR/$LABEL.plist $PLIST
  3. sudo /bin/launchctl bootstrap system $PLIST
The saved files are in $BACKUP_DIR.
EOF
}

# restore_former CASE: put the machine back as it was. Returns 1 when something
# could not be restored.
#
# The start entry is touched only after ENTRY_TOUCHED=1; before that the former
# entry still runs and only the new files are removed.
restore_former() {
    local what="$1" ok=0
    rm -f "$CONF_FILE.new" "$PLIST.new" "$PLIST.restore" 2>/dev/null || true
    if [ "$CONF_CREATED" = 1 ]; then rm -f "$CONF_FILE"; fi
    if [ "$ENTRY_TOUCHED" = 1 ]; then
        if ! entry_stop; then warn "the start entry did not stop"; ok=1; fi
    fi
    case "$what" in
        move)
            if [ "$ENTRY_TOUCHED" = 1 ]; then
                if [ -f "$BACKUP_DIR/$LABEL.plist" ]; then
                    if [ $ok -eq 0 ]; then restore_plist || ok=1; fi
                    if [ $ok -eq 0 ]; then entry_start || ok=1; fi
                else
                    rm -f "$PLIST"
                fi
            fi
            remove_new_layout
            ;;
        fresh)
            if [ "$ENTRY_TOUCHED" = 1 ]; then rm -f "$PLIST"; fi
            remove_new_layout
            ;;
        upgrade)
            if [ "$ENTRY_TOUCHED" = 1 ]; then
                if [ "$LAUNCHER_SAVED" = 1 ] && [ -f "$LAUNCHER_PREV" ]; then
                    mv -f "$LAUNCHER_PREV" "$LAUNCHER" || ok=1
                fi
                if [ -f "$BACKUP_DIR/$LABEL.plist" ] && [ $ok -eq 0 ]; then restore_plist || ok=1; fi
                if [ $ok -eq 0 ]; then entry_start || ok=1; fi
            fi
            ;;
    esac
    if [ $ok -eq 0 ]; then rm -rf "$BACKUP_DIR"; fi
    return $ok
}

# restore_plist: the saved entry goes back by rename.
restore_plist() {
    [ -f "$BACKUP_DIR/$LABEL.plist" ] || return 1
    cp "$BACKUP_DIR/$LABEL.plist" "$PLIST.restore" \
        && chmod 644 "$PLIST.restore" && chown root:wheel "$PLIST.restore" \
        && mv -f "$PLIST.restore" "$PLIST"
}

# fail_restore REASON: ends the script. The restore itself happens at the single
# exit point (on_exit), so no caller can forget it.
fail_restore() {
    die "${2:-1}" "$1"
}

# ---------------------------------------------------------------- waiting

# wait_result RC WHAT: maps the exit code of `riot-launcher wait`.
wait_failed() {
    local rc="$1"
    case "$rc" in
        13) NO_RESTORE=1; die 1 "The device was uninstalled from the dashboard during the install. Nothing was restored." ;;
        10) fail_restore "The new agent did not pass its trial and was rolled back." ;;
        11) fail_restore "The launcher refused the new agent." ;;
        12) fail_restore "The launcher gave no result within the time limit." ;;
        *)  fail_restore "Waiting for the launcher failed (exit $rc)." ;;
    esac
}

# run_wait ARGS...: runs `riot-launcher wait` in the background and waits with
# the builtin, so a trapped signal (TERM, INT) ends the script at once and the
# restore runs; on_exit stops the child.
run_wait() {
    local rc
    "$LAUNCHER" wait "$@" &
    WAIT_PID=$!
    wait "$WAIT_PID"
    rc=$?
    WAIT_PID=''
    return $rc
}

wait_healthy() {
    local rc
    run_wait --healthy --launcher-version "$STAMP_VERSION" --timeout "$WAIT_HEALTHY_SECONDS"
    rc=$?
    if [ "$rc" = 0 ]; then
        LAUNCHER_HEALTHY=1
        return 0
    fi
    wait_failed "$rc"
}

wait_id() {
    local id="$1" rc
    run_wait --id "$id" --timeout "$WAIT_TRIAL_SECONDS"
    rc=$?
    if [ "$rc" = 0 ]; then return 0; fi
    if [ "$CASE" = 'upgrade' ] && [ "$LAUNCHER_HEALTHY" = 1 ] && [ "$rc" != 13 ]; then
        # The launcher is upgraded and works: keep it. Only the agent trial failed.
        NO_RESTORE=1
        rm -rf "$BACKUP_DIR"
        if [ "$rc" = 12 ]; then
            die 1 "The trial gave no result within the time limit. The launcher is upgraded and finishes the trial by itself; look at the dashboard for the result."
        fi
        die 1 "The new agent did not pass its trial. The launcher is upgraded and the previous agent runs."
    fi
    wait_failed "$rc"
}

# launcher_state: idle, ready, trial or rollback; idle when there is no state file.
launcher_state() {
    local f="$STATE_DIR/launcher.json" s=''
    if [ ! -f "$f" ] || [ -L "$f" ]; then printf 'idle'; return 0; fi
    s=$(grep -Eo '"state"[[:space:]]*:[[:space:]]*"(idle|ready|trial|rollback)"' "$f" | head -n 1 | sed 's/.*"\([a-z]*\)"$/\1/') || true
    printf '%s' "${s:-idle}"
}

# wait_idle: a running trial must not be cut off by a launcher upgrade (ADD
# section 7). Bounded to 2 minutes (IDLE_BUDGET_SECONDS); then exit 1 with nothing changed.
wait_idle() {
    local i state
    if ! entry_loaded; then return 0; fi
    for i in $(seq 1 $((IDLE_BUDGET_SECONDS / 3))); do
        state=$(launcher_state)
        if [ "$state" = idle ]; then return 0; fi
        if [ $((i % 20)) -eq 1 ]; then say "An update is in progress (state $state); waiting for it to end"; fi
        sleep 3
    done
    die 1 "An update is still in progress after $((IDLE_BUDGET_SECONDS / 60)) minutes. Nothing was changed; run this script again later."
}

# ---------------------------------------------------------------- stage

# stage_agent: prints nothing; sets STAGED_ID to the request id or ''.
STAGED_ID=''
stage_agent() {
    local installed_arg out rc line
    STAGED_ID=''
    if [ "$CASE" = 'move' ] && { [ -f "$OLD_AGENT" ] || [ -L "$OLD_AGENT" ]; }; then
        if out=$("$LAUNCHER" stage --dir "$TMP_DIR" --agent-asset "$(agent_asset)" --installed "$OLD_AGENT"); then rc=0; else rc=$?; fi
    else
        if out=$("$LAUNCHER" stage --dir "$TMP_DIR" --agent-asset "$(agent_asset)"); then rc=0; else rc=$?; fi
    fi
    if [ "$rc" != "0" ]; then
        case "$rc" in
            4) fail_restore "A folder is not safe for the agent." 4 ;;
            5) fail_restore "Another launcher is running. Stop it and run this script again." 5 ;;
            6) fail_restore "The launcher refused an older agent version." 6 ;;
            *) fail_restore "Staging the agent failed (exit $rc)." ;;
        esac
    fi
    line=$(printf '%s\n' "$out" | tail -n 1)
    case "$line" in
        same) STAGED_ID='' ;;
        staged\ *)
            STAGED_ID=${line#staged }
            whole_match "$STAGED_ID" '^[0-9a-f]{32}$' \
                || fail_restore "The launcher gave a request id that is not valid."
            ;;
        *) fail_restore "The launcher answered something unexpected while staging." ;;
    esac
}

# ---------------------------------------------------------------- the work

detect_case() {
    if [ -e "$LAUNCHER" ]; then
        CASE='upgrade'
    elif [ -e "$OLD_AGENT" ] || [ -e "$PLIST" ]; then
        CASE='move'
    else
        CASE='fresh'
    fi
}

# An earlier run was interrupted: finish its cleanup when the new layout is
# healthy, otherwise put the former state back, then carry on.
recover_interrupted() {
    local saved
    [ -d "$BACKUP_DIR" ] || return 0
    saved=''
    if [ -f "$BACKUP_DIR/case" ] && [ ! -L "$BACKUP_DIR/case" ]; then
        IFS= read -r saved < "$BACKUP_DIR/case" || true
    fi
    case "$saved" in
        move|fresh|upgrade) ;;
        *) die 1 "$BACKUP_DIR exists but its case file is not valid. Look at it, move it away and run this script again." ;;
    esac
    say "An earlier run was interrupted ($saved)"
    if [ -x "$LAUNCHER" ] && entry_loaded \
        && "$LAUNCHER" wait --healthy --launcher-version "$STAMP_VERSION" --timeout 20 >/dev/null 2>&1; then
        # healthy is true from the first contact, not from the commit: a trial may
        # still run, and then the old agent and the backup are still needed.
        wait_idle
        say "The new layout is healthy; finishing the cleanup"
        if [ "$saved" = 'move' ]; then rm -f "$OLD_AGENT"; fi
        rm -rf "$BACKUP_DIR"
        return 0
    fi
    say "The new layout is not healthy; restoring the former state"
    CASE="$saved"
    ENTRY_TOUCHED=1
    if [ -f "$LAUNCHER_PREV" ]; then LAUNCHER_SAVED=1; fi
    restore_former "$saved" || { manual_step; exit 7; }
}

older_than_installed() {
    local installed
    installed=''
    if [ -f "$AGENT" ]; then installed=$(embedded_version "$AGENT"); fi
    if [ -z "$installed" ] && [ -f "$OLD_AGENT" ] && [ ! -L "$OLD_AGENT" ]; then installed=$(embedded_version "$OLD_AGENT"); fi
    if [ -n "$installed" ] && version_greater "$installed" "$STAMP_VERSION"; then
        die 6 "The installed agent ($installed) is newer than this release ($STAMP_VERSION). Nothing was changed."
    fi
}

# nothing_to_do: same launcher, same agent, same entry, and it is loaded.
nothing_to_do() {
    local want_agent have_launcher have_agent
    [ -x "$LAUNCHER" ] && [ -f "$AGENT" ] && [ ! -d "$BACKUP_DIR" ] || return 1
    have_launcher=$(sha256_of "$LAUNCHER") || return 1
    [ "$have_launcher" = "$STAMP_SHA256" ] || return 1
    want_agent=$(listed_hash "$(agent_asset)") || return 1
    have_agent=$(sha256_of "$AGENT") || return 1
    [ "$have_agent" = "$want_agent" ] || return 1
    write_plist "$TMP_DIR/expected.plist" || return 1
    cmp -s "$TMP_DIR/expected.plist" "$PLIST" || return 1
    entry_loaded || return 1
    return 0
}

save_backup() {
    enter_critical
    make_dir 700 "$BACKUP_DIR"
    if [ -f "$PLIST" ] && [ ! -L "$PLIST" ]; then
        cp "$PLIST" "$BACKUP_DIR/$LABEL.plist" || die 1 "Could not save the old start entry."
        HAD_PLIST=1
    fi
    printf '%s\n' "$CASE" > "$BACKUP_DIR/case"
}

install_launcher_file() {
    local dest="$LAUNCHER.new"
    cp "$TMP_DIR/riot-launcher" "$dest" || die 1 "Could not copy the launcher."
    chown root:wheel "$dest"
    chmod 755 "$dest"
    if [ -f "$LAUNCHER" ]; then
        rm -f "$LAUNCHER_PREV"
        cp -p "$LAUNCHER" "$LAUNCHER_PREV" || die 1 "Could not keep the previous launcher."
        LAUNCHER_SAVED=1
    fi
    mv -f "$dest" "$LAUNCHER" || die 1 "Could not install the launcher."
}

do_install() {
    local existed
    say "Case: $CASE"
    create_folders
    # Missing items are fine here; the full check runs once the launcher is in.
    run_check --before-install
    existed=0
    if [ -f "$CONF_FILE" ]; then existed=1; fi

    # A running trial must not be cut off (ADD section 7); nothing is changed yet.
    if [ "$CASE" = 'upgrade' ]; then wait_idle; fi
    # Nothing is changed unless the time left covers the waits after the change.
    if [ "$(seconds_since_start)" -gt $((OVERALL_SECONDS - WAIT_HEALTHY_SECONDS - WAIT_TRIAL_SECONDS - 60)) ]; then
        die 1 "This run was too slow before the change (limit $((OVERALL_SECONDS / 60)) minutes in all). Nothing was changed; run this script again."
    fi
    save_backup
    if [ "$existed" = 0 ]; then
        say "Writing $CONF_FILE (mode 0600, remote features off)"
        write_config || die 1 "Could not write $CONF_FILE."
        CONF_CREATED=1
    else
        say "Keeping the existing configuration ($CONF_FILE)"
        if [ -n "$SERVER" ] || [ -n "$KEY" ] || [ -n "$BOOTSTRAP_KEY" ]; then
            say "The server and key parameters are ignored: a configuration already exists."
        fi
    fi

    # The entry must be stopped before staging: stage needs the launcher lock.
    if [ "$CASE" = 'upgrade' ]; then
        say "Stopping the start entry"
        ENTRY_TOUCHED=1
        entry_stop || fail_restore "The start entry did not stop."
    fi
    say "Installing the launcher"
    install_launcher_file
    run_check

    say "Staging the agent for its trial"
    stage_agent

    say "Writing the start entry and starting it"
    ENTRY_TOUCHED=1
    if [ "$CASE" = 'move' ]; then
        entry_stop || fail_restore "The old start entry did not stop."
    fi
    install_plist || fail_restore "Could not write the start entry."
    entry_start || fail_restore "launchd would not load the start entry."

    if [ "$CASE" = 'upgrade' ]; then
        wait_healthy
    fi
    if [ -n "$STAGED_ID" ]; then
        say "Waiting for the agent trial (up to $((WAIT_TRIAL_SECONDS / 60)) minutes)"
        wait_id "$STAGED_ID"
    else
        wait_healthy
    fi

    if [ "$CASE" = 'move' ] && { [ -e "$OLD_AGENT" ] || [ -L "$OLD_AGENT" ]; }; then
        rm -f "$OLD_AGENT"
    fi
    rm -rf "$BACKUP_DIR"
    say "Done. rIOt agent $STAMP_VERSION is managed by riot-launcher."
}

main() {
    START_TIME=$(/bin/date +%s)
    parse_args "$@"
    if [ "$(uname -s)" != 'Darwin' ]; then die 2 "This script is for macOS."; fi
    if [ "$(id -u)" != '0' ]; then
        die 2 "Run this script as root: sudo /bin/bash ./install-macos.sh"
    fi
    require_stamp
    require_script_file
    detect_arch
    trap '' PIPE
    trap on_exit EXIT
    prepare_temp
    obtain_assets
    verify_downloads
    say "rIOt agent installer $STAMP_VERSION (macOS $ARCH): release files verified"

    # Before anything is read or created (SEC-001).
    run_check --before-install

    recover_interrupted
    detect_case
    if [ "$CASE" = 'fresh' ] && [ ! -f "$CONF_FILE" ] && [ -z "$SERVER" ]; then
        die 2 "A fresh install needs --server. Nothing was changed."
    fi
    if [ "$CASE" = 'move' ] && [ ! -f "$CONF_FILE" ] && [ -z "$SERVER" ]; then
        die 2 "The old install has no $CONF_FILE; pass --server. Nothing was changed."
    fi
    older_than_installed
    if nothing_to_do; then
        say "Nothing to do: launcher and agent are already at $STAMP_VERSION."
        exit 0
    fi
    do_install
}

# Everything runs from here, so a cut or changed file cannot run in part.
main "$@"
