#!/system/bin/sh
# Stop soloist-service.sh and everything it started.
BB=${BUSYBOX:-/vendor/xbin/busybox}
S=${SOLOIST_BASE:-/data/local/tmp/soloist}
V=${VOICE_DIR:-/data/local/tmp/voice}
# ps shows argv0 without its directory on Android, so ledd has to match by name
PAT="soloist-service.sh|/opt/soloist/soloist|soloist --|pulseaudio -n -F /etc/pulse/soloist.pa|aaudio_pipe 44100|xray run -c /etc/xray.json|voiced run|^ *[0-9]+ ([^ ]*/)?ledd( |$)|app_process /system/bin Mic|/opt/airplay/shairport-sync|/opt/airplay/nqptp|avahi-daemon|dbus-daemon"
# supervisors first so nothing respawns, then the rest
for pass in 1 2; do
    for p in $(ps -A -o PID,ARGS | grep -E "$PAT" | grep -v -E "grep|stop.sh" | $BB awk '{print $1}'); do
        $BB kill -9 $p 2>/dev/null
    done
    sleep 1
done
rm -f "$S/rootfs/root/.config/pulse/"*-runtime/pid "$S/rootfs/run/dbus/pid" "$S/rootfs/run/dbus/system_bus_socket" "$S/rootfs/run/avahi-daemon/pid" 2>/dev/null
ps -A -o PID,ARGS | grep -E "$PAT" | grep -v -E "grep|stop.sh" || echo stopped
