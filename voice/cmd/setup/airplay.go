package main

import (
	"fmt"
	"path/filepath"
	"strings"

	"voice/internal/adb"
)

const (
	airplayDir    = "/opt/airplay"
	airplayUpload = adb.Tmp + "/airplay-upload"
	airplayURL    = "https://github.com/yniyniyni/librestation/releases/download/airplay-bins-2026-12-17/airplay-bins-arm64.tar.gz"
	airplaySHA256 = "84938584c86c0c898d549e0ec7205581399932339258241b612f6e518c6d3170"
)

var airplayArchive = download{
	name:   "airplay-bins-arm64.tar.gz",
	url:    airplayURL,
	sha256: airplaySHA256,
}

func checkAirPlay(e *env) (bool, string, error) {
	if ok, _, err := checkRootfs(e); err != nil || !ok {
		return false, "нужен rootfs", err
	}
	r := rootfs + airplayDir
	ok, err := e.d.RootOK(strings.Join([]string{
		"test -x " + r + "/shairport-sync",
		"test -x " + r + "/nqptp",
		"test -x " + rootfs + "/usr/sbin/avahi-daemon",
	}, "\n"))
	return ok, "", err
}

func fixAirPlay(e *env) error {
	cache := filepath.Join(e.repo, ".cache", "airplay")
	path, err := fetchCached(e.u, cache, airplayArchive)
	if err != nil {
		return err
	}
	e.u.say("Устанавливаю AirPlay 2 (shairport-sync + nqptp) в rootfs…")
	if _, err := e.d.Shell("rm -rf " + airplayUpload + " && mkdir -p " + airplayUpload); err != nil {
		return err
	}
	defer e.d.Shell("rm -rf " + airplayUpload)
	if err := e.d.Push(path, airplayUpload+"/"+airplayArchive.name); err != nil {
		return err
	}
	out, err := e.d.Root(airplayInstallScript())
	if s := strings.TrimSpace(out); s != "" && err != nil {
		e.u.say("%s", s)
	}
	return err
}

func airplayInstallScript() string {
	r := rootfs + airplayDir
	return strings.Join([]string{
		"BB=/vendor/xbin/busybox",
		"rm -rf " + r + " && mkdir -p " + r + " " + rootfs + "/etc/dbus-1/system.d",
		"$BB zcat " + airplayUpload + "/" + airplayArchive.name + " | $BB tar -x -C " + r + " -f -",
		"chmod 755 " + r + "/shairport-sync " + r + "/nqptp",
		"mv -f " + r + "/shairport-sync-dbus-policy.conf " + rootfs + "/etc/dbus-1/system.d/shairport-sync-dbus-policy.conf",
		"chmod 644 " + rootfs + "/etc/dbus-1/system.d/shairport-sync-dbus-policy.conf",
		"sh " + soloistDir + `/chroot.sh /bin/sh -c 'set -e; apt-get update; DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends avahi-daemon libavahi-client3 libgcrypt20 libplist-2.0-4 libconfig11 libpopt0; apt-get clean; rm -rf /var/lib/apt/lists/*'`,
		avahiConfigSnippet(rootfs + "/etc/avahi/avahi-daemon.conf"),
		"sh " + soloistDir + "/chroot.sh " + airplayDir + "/shairport-sync -V >/dev/null",
	}, "\n")
}

// avahiConfigSnippet configures Avahi inside the chroot to avoid localhost hostname
// conflicts and only advertise on wlan0.
func avahiConfigSnippet(confPath string) string {
	return fmt.Sprintf(`if [ -f %[1]s ]; then
  sed -i -e 's/^#*host-name=.*/host-name=librestation/' -e 's/^#*allow-interfaces=.*/allow-interfaces=wlan0/' %[1]s
fi`, confPath)
}
