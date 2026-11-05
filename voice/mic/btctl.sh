#!/system/bin/sh
# Device launcher: root Bluetooth helper. Reads commands from stdin, one JSON line back per command. Needs root (use mysudo).
BASE=${SOLOIST_BASE:-/data/local/tmp/soloist}
VOICE=${VOICE_DIR:-/data/local/tmp/voice}
. "$BASE/javaenv.sh"
export CLASSPATH="$VOICE/mic.dex"
exec app_process /system/bin BtCtl "$@"
