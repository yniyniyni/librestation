#!/system/bin/sh
# Spotify Soloist receiver on Android:
#   soloist (Debian chroot) -> PulseAudio pipe-sink -> FIFO -> aaudio_pipe -> audioserver.
# Run as root. Each part is restarted on its own if it dies.

BB=${BUSYBOX:-/vendor/xbin/busybox}
S=${SOLOIST_BASE:-/data/local/tmp/soloist}
V=${VOICE_DIR:-/data/local/tmp/voice}
R=${ROOTFS_DIR:-$S/rootfs}
LOG=${SOLOIST_LOG:-$S/soloist.log}
FIFO=$R/tmp/pulse-out.fifo
NAME="Яндекс Станция"

log() { echo "--- $* $(date)" >> $LOG; }

# keep one pipeline alive, logging to $LOG; $1 = label, rest = command
supervise() {
    label=$1; shift
    while true; do
        log "start $label"
        "$@" >> $LOG 2>&1
        log "exit $label rc=$?"
        sleep 3
    done
}

# Android Go binaries have no zoneinfo and TZ is unset: derive it from the system property
TZ=$(getprop persist.sys.timezone)
[ -n "$TZ" ] || TZ=Europe/Moscow
export TZ

until getprop init.svc.audioserver | grep -q running; do
    sleep 5
done

# the PulseAudio config is deployed next to this script (the rootfs is root-only)
[ -s $S/soloist.pa ] && cp $S/soloist.pa $R/etc/pulse/soloist.pa

# Soloist does not keep to --cache-size (it grew past 700 MB at 300 and
# nearly filled /data). The cache is one file per track and only saves
# downloads, so the oldest files go until it fits; the newest is never cut.
CACHE=$R/var/cache/soloist/cache
CACHE_MAX=$((300 * 1024 * 1024))
trim_cache() {
    total=0
    $BB ls -lt $CACHE/*/*.file 2>/dev/null | while read -r _ _ _ _ size _ _ _ f; do
        total=$((total + size))
        [ $total -gt $CACHE_MAX ] && rm -f "$f"
    done
}
trim_cache
( while true; do sleep 300; trim_cache; done ) &

[ -p $FIFO ] || { rm -f $FIFO; mkfifo $FIFO; }
# a pid file left by a power cut makes pulseaudio refuse to start
rm -f $R/root/.config/pulse/*-runtime/pid

# trim the log on start; it only grows by restarts and warnings
[ -f $LOG ] && [ "$(wc -c < $LOG)" -gt 1000000 ] && tail -c 200000 $LOG > $LOG.tmp && mv $LOG.tmp $LOG

# opening the FIFO read-write keeps aaudio_pipe from seeing EOF when pulseaudio restarts
# voiced writes $S/gain: the inverse of Soloist's software volume (see voice/internal/volume)
supervise aaudio_pipe sh -c "exec $S/aaudio_pipe 44100 $S/gain <> $FIFO" &

supervise pulseaudio sh $S/chroot.sh pulseaudio -n -F /etc/pulse/soloist.pa \
    --exit-idle-time=-1 --daemonize=no --log-target=stderr --log-level=error &

# AirPlay 2 (when installed by ./setup): its own FIFO/gain, plus D-Bus, Avahi, and NQPTP
if [ -x $R/opt/airplay/shairport-sync ]; then
    AP_FIFO=$R/tmp/airplay-out.fifo
    [ -p $AP_FIFO ] || { rm -f $AP_FIFO; mkfifo $AP_FIFO; }
    [ -s $S/airplay-gain ] || echo 1 > $S/airplay-gain
    mkdir -p $R/run/dbus $R/run/avahi-daemon
    rm -f $R/run/dbus/pid $R/run/dbus/system_bus_socket $R/run/avahi-daemon/pid
    supervise aaudio_pipe_ap sh -c "exec $S/aaudio_pipe 44100 $S/airplay-gain <> $AP_FIFO" &
    supervise dbus sh $S/chroot.sh dbus-daemon --system --nofork --nopidfile &
    supervise avahi sh -c "sleep 2; exec sh $S/chroot.sh avahi-daemon --no-drop-root --no-rlimits" &
    supervise nqptp sh $S/chroot.sh /opt/airplay/nqptp &
fi

# Spotify's login hosts are blocked from this network, so Soloist goes through a local
# Xray proxy when $S/xray.json exists (socks on 127.0.0.1:1080, http on 127.0.0.1:1081);
# ./setup installs it or records that the proxy lives on the router
PROXY_ENV=
if [ -s $S/xray.json ]; then
    cp $S/xray.json $R/etc/xray.json
    chmod 600 $S/xray.json $R/etc/xray.json
    supervise xray sh $S/chroot.sh ${XRAY_BIN:-/opt/xray/xray} run -c /etc/xray.json &
    PROXY_ENV="HTTPS_PROXY=http://127.0.0.1:1081 HTTP_PROXY=http://127.0.0.1:1081 ALL_PROXY=socks5h://127.0.0.1:1080 NO_PROXY=localhost,127.0.0.1"
fi

# Soloist needs the network and its key; alarms, the panel and the rest below do
# not, so a speaker that starts with no Wi-Fi must not wait for them.
(
    until ip -4 addr show wlan0 | grep -q inet; do
        sleep 5
    done
    if [ ! -s $S/api-key ]; then
        log "no API key in $S/api-key, Soloist not starting"
        exit 0
    fi
    mkdir -p $R/etc/soloist
    cp $S/api-key $R/etc/soloist/api-key
    chmod 600 $S/api-key $R/etc/soloist/api-key

    sleep 3
    # extra flags (e.g. --verbose) from $S/flags; chroot.sh clears the environment, so pass them inline
    SOLOIST_FLAGS=$(cat $S/flags 2>/dev/null)
    supervise soloist sh $S/chroot.sh /bin/sh -c \
        'export PULSE_SERVER=unix:/tmp/pulse.sock $2; exec /opt/soloist/soloist \
            --device-name "$0" --api-key "$(cat /etc/soloist/api-key)" \
            --data-dir /var/lib/soloist --cache-dir /var/cache/soloist --cache-size 300 \
            --initial-volume 15 --ws 127.0.0.1:9771 $1' "$NAME" "$SOLOIST_FLAGS" "$PROXY_ENV" &
    wait
) &

# Bluetooth event app (org.librestation.bt): keep its service started; a repeat start is harmless
( . $S/javaenv.sh; while true; do am startservice -n org.librestation.bt/.Events >/dev/null 2>&1; sleep 60; done ) &

# LED daemon: clock, volume ring and carousel on the front panel
supervise ledd $V/ledd -assets $V/assets -data $V/data -sock $V/ledd.sock &
# voiced reaches Gemini through the same proxy (env runs it as is without one)
supervise voiced env $PROXY_ENV $V/voiced run -data $V/data -mic-cmd "sh $V/mic.sh" -gain-file $S/gain -airplay-gain-file $S/airplay-gain -led-sock $V/ledd.sock -ledd http://127.0.0.1:8781 -spotify-device "$NAME" &

wait
