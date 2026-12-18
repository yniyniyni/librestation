package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"voice/internal/adb"
	"voice/internal/ycmd"
)

// Paths on the speaker; the device-side scripts use the same defaults.
const (
	soloistDir = adb.Tmp + "/soloist"
	voiceDir   = adb.Tmp + "/voice"
	rootfs     = soloistDir + "/rootfs"
	bootHook   = adb.Tmp + "/myscript-max.sh" // run as root at boot by the root kit
	startLine  = "sh " + soloistDir + "/start.sh"
)

// The prepared Debian rootfs, published as a GitHub Release asset; make your
// own with ./setup export-rootfs.
const (
	rootfsURL    = "https://github.com/yniyniyni/librestation/releases/download/rootfs-2026-10-31/rootfs.tar.xz"
	rootfsSHA256 = "522d856fc3d165aba1ccc4c1f5ad93cdbf84d7f97a1e94463846e4bd6b4d5dad"
)

type env struct {
	u    *ui
	d    *adb.Device
	host string // speaker IP, for the web panel
	repo string // repository root on this computer
}

// step is one thing a working speaker needs. check says whether it is in
// place; fix (nil = only by hand, see hint) puts it there.
type step struct {
	name     string
	optional bool // a missing optional step is not a failure
	check    func(*env) (ok bool, detail string, err error)
	fix      func(*env) error
	ask      string // question before fix; "" = fix without asking
	hint     string // what to do by hand when there is no fix or it failed
	// update, when set, is offered even when the step is in place.
	update string
}

func steps() []step {
	return []step{
		{name: "Инструменты на компьютере", check: checkHost,
			hint: "нужны adb, go, javac, python3, Android SDK (ANDROID_SDK) и NDK (NDK или $ANDROID_SDK/ndk/*); см. README"},
		{name: "Root на колонке", check: checkRoot,
			hint: "нужен рут с командой mysudo; без него установка невозможна"},
		{name: "Свободное место на /data", check: checkSpace,
			hint: "освободите место на /data: rootfs занимает около 1,5 ГБ"},
		{name: "Программы проекта на колонке", check: checkDeployed, fix: fixDeploy,
			ask: "Собрать и залить voiced, ledd, aaudio_pipe и скрипты?", update: "Пересобрать и залить текущую версию?"},
		{name: "Java-окружение для микрофона", check: checkJavaEnv, fix: fixJavaEnv,
			ask:  "Сгенерировать javaenv.sh из окружения колонки?",
			hint: "запустите voice/deploy.sh или создайте " + javaEnv + " с export BOOTCLASSPATH, ANDROID_ROOT, ANDROID_DATA из adb shell"},
		{name: "Debian rootfs с PulseAudio", check: checkRootfs, fix: fixRootfs,
			ask:  "Залить и распаковать rootfs (архив rootfs.tar.xz)?",
			hint: "нужен архив Debian arm64 с PulseAudio: на работающей колонке его делает ./setup export-rootfs, см. README"},
		{name: "Spotify Soloist", check: checkSoloist, fix: fixSoloist,
			ask:  "Положить бинарник Soloist в rootfs?",
			hint: "Soloist для linux/aarch64 получают у Spotify; в репозитории его нет"},
		{name: "Ключ Soloist", check: fileCheck(soloistDir + "/api-key"), fix: fixKey("Soloist API key", soloistDir+"/api-key"),
			ask: "Ввести ключ Soloist сейчас?"},
		{name: "Ключ Gemini (разметка срабатываний)", optional: true, check: fileCheck(voiceDir + "/gemini.key"),
			fix: fixKey("Gemini API key (https://aistudio.google.com/apikey)", voiceDir+"/gemini.key"),
			ask: "Ввести ключ Gemini? Без него срабатывания не проверяются"},
		{name: "Прокси для Spotify и Gemini", optional: true, check: checkProxy, fix: fixProxy,
			ask: "Выбрать, где работает прокси?", update: "Сменить, где работает прокси?"},
		{name: "Автозапуск", check: checkAutostart, fix: fixAutostart,
			ask:  "Добавить запуск в " + bootHook + "?",
			hint: "добавьте `" + startLine + "` в загрузочный скрипт вашего рута (от root)"},
		{name: "Яндекс: голосовой стек io.sdk удалён", check: checkIOSDK, fix: fixIOSDK,
			ask: "Удалить com.yandex.io.sdk? Он держит микрофон и рисует на кольце; обратимо: " + restoreIOSDK},
		{name: "Быстрые команды Яндекса", optional: true, check: checkYcmd, fix: fixYcmd,
			ask: "Достать модель быстрых команд из прошивки колонки?"},
		{name: "Готовые слова «Алиса» и «Яндекс»", optional: true, check: checkWake, fix: fixWake,
			ask: "Достать модели этих слов из прошивки колонки? Включаются в панели, в разделе «Слова»"},
		{name: "Нейросетевой детектор речи (VAD)", optional: true, check: checkVAD, fix: fixVAD,
			ask: "Достать модель детектора речи (VAD) из прошивки колонки? Улучшает определение конца фразы и перебивания."},
		{name: "Мелодии будильника", optional: true, check: checkAlarmSounds, fix: fixAlarmSounds,
			ask: "Достать мелодии будильника и таймера из прошивки колонки? Без них звенит простой встроенный сигнал."},
		{name: "Звуки Bluetooth", optional: true, check: checkBTSounds, fix: fixBTSounds,
			ask: "Достать звуки включения и выключения Bluetooth из прошивки колонки? Без них Bluetooth включается молча."},
		{name: "Яндекс: лишние приложения удалены", optional: true, check: checkYandexApps, fix: fixYandexApps,
			ask: "Удалить их? Проверено на Станции Макс: звук, сеть и команды работают; обратимо: " + restoreApp},
		{name: "Старые файлы прежних версий", optional: true, check: checkLeftovers, fix: fixLeftovers,
			ask: "Удалить их?"},
		{name: "Кэш Soloist", check: checkCache, fix: fixCache,
			ask: "Очистить кэш? Soloist перезапустится, музыка прервётся"},
		{name: "Сервисы запущены", check: checkServices, fix: fixServices,
			ask: "Перезапустить сервисы?"},
		{name: "Веб-панель и микрофон", check: checkPanel,
			hint: "смотрите лог: adb shell -tt 'mysudo -n tail -50 " + soloistDir + "/soloist.log'"},
		{name: "Модель Gemini", optional: true, check: checkModel, fix: fixModel,
			ask: "Выбрать модель?", update: "Выбрать другую модель Gemini?"},
		{name: "Запасной голос Piper", optional: true, check: checkPiper, fix: fixPiper,
			ask:  "Скачать Piper (запасной голос без интернета, около 90 МБ) и поставить в rootfs?",
			hint: "нужны Piper и голос ru_RU-irina-medium в rootfs: /opt/piper/piper, voice.onnx, voice.onnx.json"},
		{name: "AirPlay 2 (shairport-sync + nqptp)", optional: true, check: checkAirPlay, fix: fixAirPlay,
			ask:  "Скачать и установить AirPlay 2 (shairport-sync + nqptp + avahi-daemon) в rootfs?",
			hint: "нужны /opt/airplay/shairport-sync, /opt/airplay/nqptp и avahi-daemon в rootfs"},
		{name: "Spotify Web API", optional: true, check: checkSpotify, fix: fixSpotify,
			ask: "Привязать Spotify для ассистента?", update: "Привязать Spotify заново?"},
		{name: "Ассистент", optional: true, check: checkAssistant},
	}
}

func checkHost(e *env) (bool, string, error) {
	var miss []string
	for _, c := range []string{"adb", "go", "javac", "python3"} {
		if _, err := exec.LookPath(c); err != nil {
			miss = append(miss, c)
		}
	}
	sdk := androidSDK()
	if sdk == "" {
		miss = append(miss, "Android SDK")
	} else if ndk := os.Getenv("NDK"); ndk == "" {
		if m, _ := filepath.Glob(filepath.Join(sdk, "ndk", "*")); len(m) == 0 {
			miss = append(miss, "Android NDK")
		}
	}
	if len(miss) > 0 {
		return false, "нет: " + strings.Join(miss, ", "), nil
	}
	return true, "SDK " + sdk, nil
}

func androidSDK() string {
	if s := os.Getenv("ANDROID_SDK"); s != "" {
		return s
	}
	if runtime.GOOS == "darwin" {
		if h, err := os.UserHomeDir(); err == nil {
			p := filepath.Join(h, "Library", "Android", "sdk")
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return ""
}

func checkRoot(e *env) (bool, string, error) {
	model, _ := e.d.Shell("getprop ro.product.device")
	model = strings.TrimSpace(model)
	out, err := e.d.Root("id -u")
	if err != nil {
		return false, err.Error(), nil
	}
	if strings.TrimSpace(out) != "0" {
		return false, "mysudo не дал root: " + strings.TrimSpace(out), nil
	}
	detail := "модель " + model
	if model != "yandexstation_2" {
		detail += " — проект сделан для Станции Макс (yandexstation_2), остальное не проверялось"
	}
	return true, detail, nil
}

func checkSpace(e *env) (bool, string, error) {
	out, err := e.d.Shell("df -k /data | tail -1")
	if err != nil {
		return false, "", err
	}
	f := strings.Fields(out)
	if len(f) < 4 {
		return false, "", fmt.Errorf("df: %q", out)
	}
	var free int64
	fmt.Sscan(f[3], &free)
	mb := free / 1024
	// The rootfs takes about 1.5 GB; once it is in, logs, hits and models
	// need little.
	need := int64(100)
	if ok, _ := e.d.RootOK("test -d " + rootfs + "/usr"); !ok {
		need = 1700
	}
	if ok, _ := e.d.RootOK("test -x " + rootfs + piperDir + "/piper"); !ok {
		need += 100 // Piper and its voice
	}
	if mb < need {
		return false, fmt.Sprintf("свободно %d МБ, нужно хотя бы %d", mb, need), nil
	}
	return true, fmt.Sprintf("свободно %d МБ", mb), nil
}

// btApp is the event app deploy.sh installs; Bluetooth's events come from it.
const btApp = "org.librestation.bt"

func checkDeployed(e *env) (bool, string, error) {
	ok, err := e.d.RootOK(strings.Join([]string{
		"test -x " + voiceDir + "/voiced", "test -x " + voiceDir + "/ledd", "test -s " + voiceDir + "/mic.dex",
		"test -x " + soloistDir + "/aaudio_pipe", "test -s " + soloistDir + "/soloist-service.sh",
		"test -s " + soloistDir + "/setup-rootfs.sh", "test -s " + voiceDir + "/btctl.sh",
		"ls -d /data/app/" + btApp + "-* >/dev/null 2>&1"}, "\n"))
	return ok, "", err
}

func fixDeploy(e *env) error {
	cmd := exec.Command("sh", filepath.Join(e.repo, "voice", "deploy.sh"))
	cmd.Env = append(os.Environ(), "ADB_DEVICE="+e.d.Serial)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// javaEnvVars are what app_process needs to start Java (mic.sh, hwvol.sh);
// mysudo strips them, so javaenv.sh keeps them from the adb shell environment.
var javaEnvVars = []string{"BOOTCLASSPATH", "ANDROID_ROOT", "ANDROID_DATA"}

const javaEnv = soloistDir + "/javaenv.sh"

// javaEnvCheck prints why javaenv.sh is unusable and exits non-zero.
var javaEnvCheck = `f=` + javaEnv + `
[ -s "$f" ] || { echo "нет $f"; exit 1; }
unset ` + strings.Join(javaEnvVars, " ") + `
. "$f"
for v in ` + strings.Join(javaEnvVars, " ") + `; do
	eval "x=\${$v:-}"
	[ -n "$x" ] || { echo "javaenv.sh не задаёт $v"; exit 1; }
done`

func checkJavaEnv(e *env) (bool, string, error) {
	_, err := e.d.Root(javaEnvCheck)
	var re *adb.RootError
	if errors.As(err, &re) {
		return false, strings.TrimSpace(re.Output), nil
	}
	return err == nil, "", err
}

// javaEnvValue is what a sane value looks like: colon-separated paths. It also
// keeps stray adb/shell output and shell metacharacters out of a root script.
var javaEnvValue = regexp.MustCompile(`^[A-Za-z0-9_./:+-]+$`)

// javaEnvFile builds javaenv.sh from the output of printing javaEnvVars one
// per line in the adb shell.
func javaEnvFile(out string) ([]byte, error) {
	lines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(out, "\r", ""), "\n"), "\n")
	if len(lines) != len(javaEnvVars) {
		return nil, fmt.Errorf("неожиданный ответ adb shell: %q", out)
	}
	var b strings.Builder
	for i, v := range javaEnvVars {
		if lines[i] == "" {
			return nil, fmt.Errorf("%s не задан в окружении колонки", v)
		}
		if !javaEnvValue.MatchString(lines[i]) {
			return nil, fmt.Errorf("странное значение %s: %q", v, lines[i])
		}
		fmt.Fprintf(&b, "export %s=\"%s\"\n", v, lines[i])
	}
	return []byte(b.String()), nil
}

func fixJavaEnv(e *env) error {
	out, err := e.d.Shell(`printf '%s\n'` + ` "$` + strings.Join(javaEnvVars, `" "$`) + `"`)
	if err != nil {
		return fmt.Errorf("не удалось прочитать окружение: %w", err)
	}
	data, err := javaEnvFile(out)
	if err != nil {
		return err
	}
	tmp := adb.Tmp + "/.javaenv.sh"
	if err := e.d.Write(tmp, data); err != nil {
		return err
	}
	_, err = e.d.Root(fmt.Sprintf("mv -f %s %s\nchmod 644 %s", tmp, javaEnv, javaEnv))
	if err != nil {
		e.d.Shell("rm -f " + tmp)
	}
	return err
}

func checkRootfs(e *env) (bool, string, error) {
	ok, err := e.d.RootOK("test -x " + rootfs + "/usr/bin/pulseaudio\ntest -x " + rootfs + "/bin/sh")
	return ok, "", err
}

func fixRootfs(e *env) error {
	def := ""
	local := filepath.Join(e.repo, "rootfs.tar.xz")
	if _, err := os.Stat(local); err == nil {
		def = local
	} else if e.u.yes("Скачать готовый rootfs из релиза на GitHub (около 124 МБ)?", true) {
		if err := downloadRootfs(e.u, rootfsURL, local, rootfsSHA256); err != nil {
			return err
		}
		def = local
	}
	p := hostPath(e.u.ask("Путь к rootfs.tar.xz на этом компьютере", def))
	if p == "" {
		return fmt.Errorf("архив не указан")
	}
	if _, err := os.Stat(p); err != nil {
		return err
	}
	e.u.say("Заливаю архив, это может занять несколько минут…")
	// adb push runs as the shell user and soloistDir is root's, so stage it.
	tmp := adb.Tmp + "/.librestation-rootfs.tar.xz"
	if err := e.d.Push(p, tmp); err != nil {
		return err
	}
	out, err := e.d.Root(fmt.Sprintf("mkdir -p %s\nmv -f %s %s/rootfs.tar.xz\nsh %s/setup-rootfs.sh", soloistDir, tmp, soloistDir, soloistDir))
	e.u.say("%s", strings.TrimSpace(out))
	return err
}

// downloadRootfs fetches url into dest and checks its sha256, deleting the
// file on a mismatch. A file already at dest with the right hash is reused.
func downloadRootfs(u *ui, url, dest, want string) error {
	if got, err := fileSHA256(dest); err == nil && got == want {
		u.say("Архив %s уже скачан, хеш совпал.", dest)
		return nil
	}
	u.say("Скачиваю %s", url)
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("скачивание: %s", resp.Status)
	}
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h, &progress{u: u, total: resp.ContentLength}), resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	fmt.Println()
	if err != nil {
		os.Remove(dest)
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		os.Remove(dest)
		return fmt.Errorf("sha256 скачанного архива %s, а должен быть %s: файл удалён", got, want)
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// progress prints a one-line download counter as bytes are written to it.
type progress struct {
	u           *ui
	total, done int64
	shown       int64
}

func (p *progress) Write(b []byte) (int, error) {
	p.done += int64(len(b))
	if p.done-p.shown >= 1<<20 || p.done == p.total {
		p.shown = p.done
		if p.total > 0 {
			fmt.Printf("\r  %d / %d МБ", p.done>>20, p.total>>20)
		} else {
			fmt.Printf("\r  %d МБ", p.done>>20)
		}
	}
	return len(b), nil
}

func checkSoloist(e *env) (bool, string, error) {
	// -f too: test -x passes for a directory, and a dir pushed by mistake
	// ends in "exec: /opt/soloist/soloist: Permission denied"
	bin := rootfs + "/opt/soloist/soloist"
	ok, err := e.d.RootOK("test -f " + bin + "\ntest -x " + bin)
	return ok, "", err
}

func fixSoloist(e *env) error {
	p := hostPath(e.u.ask("Путь к бинарнику soloist (linux/aarch64) или к папке с ним", ""))
	if p == "" {
		return fmt.Errorf("путь не указан")
	}
	bin, err := soloistBinary(p)
	if err != nil {
		return err
	}
	tmp := adb.Tmp + "/.librestation-soloist"
	// a leftover dir at tmp would swallow the push
	if _, err := e.d.Root("rm -rf " + tmp); err != nil {
		return err
	}
	if err := e.d.Push(bin, tmp); err != nil {
		return err
	}
	dst := rootfs + "/opt/soloist/soloist"
	_, err = e.d.Root(fmt.Sprintf("mkdir -p %s/opt/soloist\nrm -rf %s\nmv -f %s %s\nchmod 755 %s", rootfs, dst, tmp, dst, dst))
	return err
}

// soloistBinary is p itself, or the soloist file inside p when p is the
// unpacked Soloist folder (binary, CHANGELOG.md, licenses).
func soloistBinary(p string) (string, error) {
	st, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return p, nil
	}
	bin := filepath.Join(p, "soloist")
	if st, err := os.Stat(bin); err != nil || st.IsDir() {
		return "", fmt.Errorf("%s — папка, и в ней нет файла soloist; укажите сам бинарник", p)
	}
	return bin, nil
}

func fileCheck(path string) func(*env) (bool, string, error) {
	return func(e *env) (bool, string, error) {
		ok, err := e.d.RootOK("test -s " + path)
		return ok, "", err
	}
}

func fixKey(prompt, path string) func(*env) error {
	return func(e *env) error {
		k := strings.TrimSpace(e.u.secret(prompt + " (ввод скрыт)"))
		if k == "" {
			return fmt.Errorf("пустой ключ, ничего не записано")
		}
		if err := e.d.WriteSecret(path, []byte(k)); err != nil {
			return err
		}
		// Keys are read at start; on a fresh speaker nothing runs yet.
		if up, _, _ := checkServices(e); up {
			e.u.say("  Перезапускаю сервисы, чтобы подхватить ключ…")
			return fixServices(e)
		}
		return nil
	}
}

func checkAutostart(e *env) (bool, string, error) {
	ok, err := e.d.RootOK("grep -q '" + soloistDir + "/start.sh' " + bootHook)
	if err == nil && !ok {
		if exists, _ := e.d.RootOK("test -f " + bootHook); !exists {
			return false, bootHook + " нет — автозапуск придётся добавить в ваш загрузочный скрипт", nil
		}
	}
	return ok, bootHook, err
}

func fixAutostart(e *env) error {
	if exists, err := e.d.RootOK("test -f " + bootHook); err != nil || !exists {
		return fmt.Errorf("%s нет", bootHook)
	}
	_, err := e.d.Root(fmt.Sprintf("printf '\\n# librestation: Spotify Connect, voice commands, LEDs\\n%s\\n' >> %s", startLine, bootHook))
	return err
}

const restoreIOSDK = "adb shell -tt 'mysudo -n cmd package install-existing com.yandex.io.sdk'"

func checkIOSDK(e *env) (bool, string, error) {
	out, err := e.d.Shell("pm list packages com.yandex.io.sdk")
	if err != nil {
		return false, "", err
	}
	return !strings.Contains(out, "package:com.yandex.io.sdk"), "", nil
}

func fixIOSDK(e *env) error {
	// ledd draws with io.sdk's stock frames; they go with its data, so copy
	// them first (deploy does it while io.sdk is there).
	have, err := e.d.RootOK("test -d " + voiceDir + "/assets/25x16")
	if err != nil {
		return err
	}
	if !have {
		if _, err := e.d.Root(fmt.Sprintf("mkdir -p %[1]s/assets\ncp -r /data/data/com.yandex.io.sdk/files/system/frontal_animation/25x16 /data/data/com.yandex.io.sdk/files/system/frontal_animation/fonts %[1]s/assets/\nchmod -R a+rX %[1]s/assets", voiceDir)); err != nil {
			return fmt.Errorf("копия анимаций экрана: %w", err)
		}
	}
	_, err = e.d.Root("pm uninstall -k --user 0 com.yandex.io.sdk")
	return err
}

// The stock quick-command and VAD models ship in the firmware; they are taken
// from the user's own speaker and are not kept in the repository.
const (
	ycmdAPK = "/system/priv-app/ServicesIosdk/ServicesIosdk.apk"
	ycmdDir = voiceDir + "/yandex/command"
	ycmdAPKDir = "assets/quark/spotter_models/command"
	vadDir  = voiceDir + "/yandex/vad"
	vadAPKDir  = "assets/quark/spotter_models/vad"
	// ycmdTmp is where the APK is unpacked: this busybox unzip has no -j, so
	// the files come out under their paths in the archive.
	ycmdTmp = voiceDir + "/yandex/.ycmd-tmp"
)

var ycmdFiles = []string{"acoustic_model.nnet", "flags.txt", "words.txt"}
var vadFiles = []string{"acoustic_model.nnet", "flags.txt", "words.txt"}

// loadYcmd checks on the host that the model in dir reads; tests replace it.
var loadYcmd = func(dir string) error {
	_, err := ycmd.Load(dir)
	return err
}

// loadVAD checks on the host that the VAD model in dir reads; tests replace it.
var loadVAD = func(dir string) error {
	_, err := ycmd.LoadVAD(dir)
	return err
}

func checkFirmwareModel(e *env, remoteDir string, files []string, load func(string) error) (bool, string, error) {
	var tests []string
	for _, f := range files {
		tests = append(tests, "test -s "+remoteDir+"/"+f)
	}
	if ok, err := e.d.RootOK(strings.Join(tests, "\n")); !ok || err != nil {
		return ok, "", err
	}
	tmp, err := os.MkdirTemp("", "ycmd")
	if err != nil {
		return false, "", err
	}
	defer os.RemoveAll(tmp)
	for _, f := range files {
		if err := e.d.Pull(remoteDir+"/"+f, filepath.Join(tmp, f)); err != nil {
			return false, "не удалось скачать модель с колонки: " + err.Error(), nil
		}
	}
	if err := load(tmp); err != nil {
		return false, "модель не читается: " + err.Error(), nil
	}
	return true, "", nil
}

func fixFirmwareModel(e *env, apkDir, remoteDir string, files []string, load func(string) error, noAPKMsg, noModelMsg string) error {
	have, err := e.d.RootOK("test -f " + ycmdAPK)
	if err != nil {
		return err
	}
	if !have {
		return fmt.Errorf("в прошивке нет ServicesIosdk.apk — %s", noAPKMsg)
	}
	// The speaker has no unzip of its own; busybox does, without -j. The temp
	// dir is cleared before and after, whether or not unpacking worked.
	// A failed step must not skip the cleanup, so the chain feeds rc (the script runs under set -e).
	// This busybox extracts the matches, then dies on the APK's later records
	// ("invalid zip magic", exit 1): unzip's status says nothing, the files do.
	var mvs strings.Builder
	for _, f := range files {
		fmt.Fprintf(&mvs, " && mv %s/%s/%s %s/", ycmdTmp, apkDir, f, remoteDir)
	}
	script := fmt.Sprintf(`rm -rf %[1]s
mkdir -p %[1]s %[2]s
rc=0
{ /vendor/xbin/busybox unzip -o %[3]s '%[4]s/*' -d %[1]s || true; }
{ true%[5]s; } || rc=1
rm -rf %[1]s
chmod -R a+rX %[6]s/yandex
[ $rc -eq 0 ]`, ycmdTmp, remoteDir, ycmdAPK, apkDir, mvs.String(), voiceDir)
	if _, err := e.d.Root(script); err != nil {
		return err
	}
	// An APK of another layout matches nothing and unzip still succeeds.
	if ok, detail, err := checkFirmwareModel(e, remoteDir, files, load); err != nil {
		return err
	} else if !ok && detail != "" {
		return fmt.Errorf("%s — другая версия прошивки?", detail)
	} else if !ok {
		return fmt.Errorf("в APK нет %s (%s) — другая версия прошивки?", noModelMsg, strings.Join(files, ", "))
	}
	// voiced reads the model at start, like the keys.
	if up, _, _ := checkServices(e); up {
		e.u.say("  Перезапускаю сервисы, чтобы подхватить модель…")
		return fixServices(e)
	}
	return nil
}

// checkYcmd: the three files are on the speaker and the model reads (they
// are pulled, about 700 KB, and loaded here as voiced would).
func checkYcmd(e *env) (bool, string, error) {
	return checkFirmwareModel(e, ycmdDir, ycmdFiles, loadYcmd)
}

func fixYcmd(e *env) error {
	return fixFirmwareModel(e, ycmdAPKDir, ycmdDir, ycmdFiles, loadYcmd,
		"быстрые команды Яндекса недоступны", "модели быстрых команд")
}

// checkVAD: the neural VAD files are on the speaker and read as voiced expects.
func checkVAD(e *env) (bool, string, error) {
	return checkFirmwareModel(e, vadDir, vadFiles, loadVAD)
}

func fixVAD(e *env) error {
	return fixFirmwareModel(e, vadAPKDir, vadDir, vadFiles, loadVAD,
		"нейросетевой VAD недоступен", "модели детектора речи")
}

// The stock trigger words ship in the same APK; like the commands they are
// taken from the user's own speaker and not kept in the repository.
const (
	wakeDir = voiceDir + "/yandex/activation"
	wakeAPK = "assets/quark/spotter_models/activation"
)

// wakeFiles are each word's files.
var wakeFiles = map[string][]string{
	"alisa":  {"acoustic_model.nnet", "flags.txt", "words.txt", "lda.mat"},
	"yandex": {"acoustic_model.nnet", "flags.txt", "words.txt"},
}

// checkWake: the words' files are on the speaker and read, as checkYcmd.
func checkWake(e *env) (bool, string, error) {
	var tests []string
	for w, files := range wakeFiles {
		for _, f := range files {
			tests = append(tests, "test -s "+wakeDir+"/"+w+"/"+f)
		}
	}
	if ok, err := e.d.RootOK(strings.Join(tests, "\n")); !ok || err != nil {
		return ok, "", err
	}
	for w, files := range wakeFiles {
		tmp, err := os.MkdirTemp("", "wake")
		if err != nil {
			return false, "", err
		}
		defer os.RemoveAll(tmp)
		for _, f := range files {
			if err := e.d.Pull(wakeDir+"/"+w+"/"+f, filepath.Join(tmp, f)); err != nil {
				return false, "не удалось скачать модель с колонки: " + err.Error(), nil
			}
		}
		if err := loadYcmd(tmp); err != nil {
			return false, w + ": модель не читается: " + err.Error(), nil
		}
	}
	return true, "", nil
}

// The ringtones, like the models, are taken from the user's own speaker and not
// kept in the repository.
const (
	alarmSoundDir = voiceDir + "/sounds/alarm"
	alarmSoundAPK = "assets/quark/sounds/common"
)

// alarmSoundFiles are the ones alarms.Sounds and alarms.TimerSound name.
var alarmSoundFiles = []string{"alarm.mp3", "alarm_from_alice.mp3", "birds.wav", "kids.wav", "timer.wav"}

func checkAlarmSounds(e *env) (bool, string, error) {
	var tests []string
	for _, f := range alarmSoundFiles {
		tests = append(tests, "test -s "+alarmSoundDir+"/"+f)
	}
	ok, err := e.d.RootOK(strings.Join(tests, "\n"))
	return ok, "", err
}

func fixAlarmSounds(e *env) error {
	have, err := e.d.RootOK("test -f " + ycmdAPK)
	if err != nil {
		return err
	}
	if !have {
		return fmt.Errorf("в прошивке нет ServicesIosdk.apk — мелодии будильника недоступны")
	}
	var names, mvs strings.Builder
	for _, f := range alarmSoundFiles {
		fmt.Fprintf(&names, " '%s/%s'", alarmSoundAPK, f)
		fmt.Fprintf(&mvs, " && mv %s/%s/%s %s/", ycmdTmp, alarmSoundAPK, f, alarmSoundDir)
	}
	// As fixYcmd: unzip's status says nothing on this busybox, the files do.
	script := fmt.Sprintf(`rm -rf %[1]s
mkdir -p %[1]s %[2]s
rc=0
{ /vendor/xbin/busybox unzip -o %[3]s%[4]s -d %[1]s || true; }
{ true%[5]s; } || rc=1
rm -rf %[1]s
chmod -R a+rX %[2]s
[ $rc -eq 0 ]`, ycmdTmp, alarmSoundDir, ycmdAPK, names.String(), mvs.String())
	if _, err := e.d.Root(script); err != nil {
		return err
	}
	if ok, _, err := checkAlarmSounds(e); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("в APK нет мелодий будильника — другая версия прошивки?")
	}
	return nil
}

// The Bluetooth sounds: the firmware's jingle (Opus, which Go cannot read, so
// the helper decodes it to WAV on the speaker) and its spoken phrase (MP3).
const (
	btSoundDir    = voiceDir + "/sounds/bluetooth"
	btSoundJingle = "assets/quark/sounds/common"
	btSoundPhrase = "assets/quark/sounds/ru-RU"
)

// btSoundFiles are the ones voiced's btSay plays.
var btSoundFiles = []string{
	"bluetooth_turning_on_jingle.wav", "bluetooth_turning_off_jingle.wav",
	"bluetooth_turning_on.mp3", "bluetooth_turning_off.mp3",
}

func checkBTSounds(e *env) (bool, string, error) {
	var tests []string
	for _, f := range btSoundFiles {
		tests = append(tests, "test -s "+btSoundDir+"/"+f)
	}
	ok, err := e.d.RootOK(strings.Join(tests, "\n"))
	return ok, "", err
}

func fixBTSounds(e *env) error {
	have, err := e.d.RootOK("test -f " + ycmdAPK)
	if err != nil {
		return err
	}
	if !have {
		return fmt.Errorf("в прошивке нет ServicesIosdk.apk — звуки Bluetooth недоступны")
	}
	// As fixYcmd: unzip's status says nothing on this busybox, the files do.
	// The helper reads its commands on stdin, one decode per jingle.
	script := fmt.Sprintf(`rm -rf %[1]s
mkdir -p %[1]s %[2]s
rc=0
{ /vendor/xbin/busybox unzip -o %[3]s '%[4]s/bluetooth_turning_on_jingle.opus' '%[4]s/bluetooth_turning_off_jingle.opus' '%[5]s/bluetooth_turning_on.mp3' '%[5]s/bluetooth_turning_off.mp3' -d %[1]s || true; }
mv %[1]s/%[5]s/bluetooth_turning_on.mp3 %[1]s/%[5]s/bluetooth_turning_off.mp3 %[2]s/ || rc=1
for w in on off; do
	echo "decode %[1]s/%[4]s/bluetooth_turning_${w}_jingle.opus %[2]s/bluetooth_turning_${w}_jingle.wav"
done | sh %[6]s/btctl.sh 2>/dev/null || true
rm -rf %[1]s
chmod -R a+rX %[2]s
[ $rc -eq 0 ]`, ycmdTmp, btSoundDir, ycmdAPK, btSoundJingle, btSoundPhrase, voiceDir)
	if _, err := e.d.Root(script); err != nil {
		return err
	}
	if ok, _, err := checkBTSounds(e); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("звуки Bluetooth не получились — другая версия прошивки или нет btctl.sh (шаг «Программы проекта»)?")
	}
	return nil
}

func fixWake(e *env) error {
	have, err := e.d.RootOK("test -f " + ycmdAPK)
	if err != nil {
		return err
	}
	if !have {
		return fmt.Errorf("в прошивке нет ServicesIosdk.apk — готовые слова недоступны")
	}
	// As fixYcmd: unzip's status says nothing on this busybox, the files do.
	var mvs strings.Builder
	for w, files := range wakeFiles {
		fmt.Fprintf(&mvs, " && mkdir -p %s/%s", wakeDir, w)
		for _, f := range files {
			fmt.Fprintf(&mvs, " && mv %s/%s/%s/%s %s/%s/", ycmdTmp, wakeAPK, w, f, wakeDir, w)
		}
	}
	script := fmt.Sprintf(`rm -rf %[1]s
mkdir -p %[1]s
rc=0
{ /vendor/xbin/busybox unzip -o %[2]s '%[3]s/*' -d %[1]s || true; }
{ true%[4]s; } || rc=1
rm -rf %[1]s
chmod -R a+rX %[5]s/yandex
[ $rc -eq 0 ]`, ycmdTmp, ycmdAPK, wakeAPK, mvs.String(), voiceDir)
	if _, err := e.d.Root(script); err != nil {
		return err
	}
	if ok, detail, err := checkWake(e); err != nil {
		return err
	} else if !ok && detail != "" {
		return fmt.Errorf("%s — другая версия прошивки?", detail)
	} else if !ok {
		return fmt.Errorf("в APK нет моделей готовых слов — другая версия прошивки?")
	}
	if up, _, _ := checkServices(e); up {
		e.u.say("  Перезапускаю сервисы, чтобы подхватить модели…")
		return fixServices(e)
	}
	return nil
}

// cacheLimitMB matches soloist-service.sh, which clears a bigger cache at
// start; Soloist itself does not keep to its --cache-size.
const cacheLimitMB = 400

func checkCache(e *env) (bool, string, error) {
	out, err := e.d.Root("du -sm " + rootfs + "/var/cache/soloist 2>/dev/null | cut -f1 || echo 0")
	if err != nil {
		return false, "", err
	}
	var mb int
	fmt.Sscan(strings.TrimSpace(out), &mb)
	return mb <= cacheLimitMB, fmt.Sprintf("%d МБ", mb), nil
}

func fixCache(e *env) error {
	_, err := e.d.Root("sh " + soloistDir + "/stop.sh >/dev/null\nrm -rf " + rootfs + "/var/cache/soloist/cache\nsh " + soloistDir + "/start.sh")
	return err
}

// yandexApps are Yandex apps a speaker running this project does not use,
// each removed on a Station Max with sound, network, commands and LEDs still
// working. Removal is for user 0 with data kept, so it can be undone. The
// platform services, launcher, settings and setup wizard stay: the system
// leans on them.
var yandexApps = []string{
	"com.yandex.android.advid",          // advertising id
	"com.yandex.launcher.updaterapp",    // app updates
	"com.yandex.tv.bugreportsender",     // bug reports to Yandex
	"com.yandex.tv.daydream",            // screensaver
	"com.yandex.tv.alice",               // Alice
	"com.yandex.tv.music",               // Yandex Music
	"com.yandex.tv.live",                // TV channels
	"com.yandex.tv.input.efir",          // TV input
	"com.yandex.tv.videoplayer",         // video
	"com.yandex.tv.webplayer",           // web player
	"com.yandex.tv.ytplayer",            // YouTube player
	"com.yandex.tv.keyboard",            // on-screen keyboard
	"ru.yandex.androidkeyboard.tv",      // on-screen keyboard
	"com.yandex.tv.remotechecker",       // remote control check
	"com.yandex.devices.payment",        // payments
	"com.yandex.devices.appstore",       // app store
	"com.yandex.devices.farm.companion", // device farm
	"com.yandex.devices.player",         // media player
}

const restoreApp = "adb shell -tt 'mysudo -n cmd package install-existing <пакет>'"

func installedYandexApps(e *env) ([]string, error) {
	out, err := e.d.Shell("pm list packages")
	if err != nil {
		return nil, err
	}
	var left []string
	for _, p := range yandexApps {
		if strings.Contains(out, "package:"+p+"\n") {
			left = append(left, p)
		}
	}
	return left, nil
}

func checkYandexApps(e *env) (bool, string, error) {
	left, err := installedYandexApps(e)
	if err != nil {
		return false, "", err
	}
	if len(left) > 0 {
		return false, fmt.Sprintf("установлено %d из %d", len(left), len(yandexApps)), nil
	}
	return true, fmt.Sprintf("%d удалено", len(yandexApps)), nil
}

func fixYandexApps(e *env) error {
	left, err := installedYandexApps(e)
	if err != nil {
		return err
	}
	var script []string
	for _, p := range left {
		script = append(script, "pm uninstall -k --user 0 "+p)
	}
	_, err = e.d.Root(strings.Join(script, "\n"))
	return err
}

// leftovers are device files of earlier versions that nothing uses now.
var leftovers = []string{
	soloistDir + "/alice-button.sh", soloistDir + "/mute-errors.sh", soloistDir + "/unmute-errors.sh",
	adb.Tmp + "/volsample.log", adb.Tmp + "/ledd-assets.sh",
}

func checkLeftovers(e *env) (bool, string, error) {
	var found []string
	for _, f := range leftovers {
		if ok, err := e.d.RootOK("test -e " + f); err != nil {
			return false, "", err
		} else if ok {
			found = append(found, filepath.Base(f))
		}
	}
	if len(found) > 0 {
		return false, strings.Join(found, ", "), nil
	}
	return true, "", nil
}

func fixLeftovers(e *env) error {
	_, err := e.d.Root("rm -f " + strings.Join(leftovers, " "))
	return err
}

// services are the device processes a working speaker runs: a name for
// people and the check, by exact process name (toybox ps cuts ARGS to base
// names). Nothing from ps is shown: Soloist's command line has its API key.
var services = []struct{ name, check string }{
	{"супервизор", "ps -A -o ARGS | grep -v grep | grep -q soloist-service.sh"},
	{"PulseAudio", "ps -A -o NAME | grep -qx pulseaudio"},
	{"aaudio_pipe", "ps -A -o NAME | grep -qx aaudio_pipe"},
	{"Soloist", "ps -A -o NAME | grep -qx soloist"},
	{"voiced", "ps -A -o NAME | grep -qx voiced"},
	{"ledd", "ps -A -o NAME | grep -qx ledd"},
}

func checkServices(e *env) (bool, string, error) {
	var down []string
	for _, s := range services {
		ok, err := e.d.RootOK(s.check)
		if err != nil {
			return false, "", err
		}
		if !ok {
			down = append(down, s.name)
		}
	}
	if len(down) > 0 {
		return false, "не работают: " + strings.Join(down, ", "), nil
	}
	return true, "", nil
}

func fixServices(e *env) error {
	if _, err := e.d.Root("sh " + soloistDir + "/stop.sh >/dev/null\nsh " + soloistDir + "/start.sh"); err != nil {
		return err
	}
	e.u.say("Жду запуска (до минуты)…")
	for range 20 {
		time.Sleep(3 * time.Second)
		if ok, _, _ := checkServices(e); ok {
			return nil
		}
	}
	return nil // checked again by the caller
}

// panelPort is the web panel's port; tests point it at a fake.
var panelPort = "8780"

// panelState reads the web panel's state into v.
func panelState(e *env, v any) error {
	c := http.Client{Timeout: 5 * time.Second}
	r, err := c.Get("http://" + e.host + ":" + panelPort + "/api/v1/state")
	if err != nil {
		return err
	}
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(v)
}

type judgeState struct {
	Judge struct {
		Available bool   `json:"available"`
		Model     string `json:"model"`
		Models    []struct {
			ID   string `json:"id"`
			Note string `json:"note"`
		} `json:"models"`
	} `json:"judge"`
}

func checkModel(e *env) (bool, string, error) {
	var s judgeState
	if err := panelState(e, &s); err != nil {
		return false, "панель не отвечает", nil
	}
	if !s.Judge.Available {
		return false, "нет ключа Gemini", nil
	}
	return true, s.Judge.Model, nil
}

func fixModel(e *env) error {
	var s judgeState
	if err := panelState(e, &s); err != nil {
		return err
	}
	if !s.Judge.Available {
		return fmt.Errorf("сначала ключ Gemini")
	}
	def := ""
	for i, m := range s.Judge.Models {
		cur := ""
		if m.ID == s.Judge.Model {
			cur, def = " (сейчас)", strconv.Itoa(i+1)
		}
		e.u.say("    %d — %s: %s%s", i+1, m.ID, m.Note, cur)
	}
	ans := e.u.ask("  Номер или имя модели", def)
	model := ans
	if n, err := strconv.Atoi(ans); err == nil {
		if n < 1 || n > len(s.Judge.Models) {
			return fmt.Errorf("нет модели с номером %d", n)
		}
		model = s.Judge.Models[n-1].ID
	}
	body, _ := json.Marshal(map[string]string{"judge_model": model})
	c := http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequest(http.MethodPatch, "http://"+e.host+":8780/api/v1/settings", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	r, err := c.Do(req)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(r.Body)
		return fmt.Errorf("панель: %s %s", r.Status, strings.TrimSpace(string(b)))
	}
	return nil
}

func checkPanel(e *env) (bool, string, error) {
	c := http.Client{Timeout: 5 * time.Second}
	var r *http.Response
	var err error
	for try := range 3 { // Wi-Fi on the speaker drops single requests now and then
		if try > 0 {
			time.Sleep(2 * time.Second)
		}
		if r, err = c.Get("http://" + e.host + ":8780/api/v1/state"); err == nil {
			break
		}
	}
	if err != nil {
		return false, "панель не отвечает: " + err.Error(), nil
	}
	defer r.Body.Close()
	var s struct {
		Audio struct {
			OK    bool    `json:"ok"`
			Error string  `json:"error"`
			Level float64 `json:"level"`
		} `json:"audio"`
		Words []struct{} `json:"words"`
	}
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
		return false, "", err
	}
	if !s.Audio.OK {
		return false, "микрофон: " + s.Audio.Error, nil
	}
	return true, fmt.Sprintf("http://%s:8780 · микрофон %.0f dBFS · слов %d", e.host, s.Audio.Level, len(s.Words)), nil
}
