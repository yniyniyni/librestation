# AirPlay 2

## Зачем

Сделать из колонки полноценный приёмник AirPlay 2 для iPhone, iPad и Mac (музыка, YouTube, подкасты, системный звук) с полной интеграцией в `librestation` — единой громкостью, единым источником музыки, голосовым управлением, приглушением при ассистенте, будильниками, индикацией, веб-панелью и Android-клиентом **[пользователь]**.

Откуда взяты решения:

- **[пользователь]** — сказал или подтвердил пользователь;
- **[проверка]** — проверка на живой колонке и в репозитории 2026-12-17;
- **[решение]** — решение автора документа, которое строитель реализует без дополнительных вопросов.

**Провалом считается:** iPhone или Mac не находит колонку в списке AirPlay, не подключается, звук идёт с перегрузом или без громкости, либо AirPlay конфликтует со Spotify/Bluetooth и мешает ассистенту или будильнику.

## Рассмотренные подходы

1. **AirPlay 1 из репозитория Debian Trixie (`shairport-sync` 4.3.7 + `avahi-daemon` через `apt`).** Самый простой путь (~15 МБ в rootfs, без своей сборки), но AirPlay 1 держит ~2-секундный буфер на старт, паузу и перемотку.
2. **AirPlay 2 (`shairport-sync --with-airplay-2` + `nqptp` + `avahi-daemon`), предсобранные бинари из GitHub Actions под `linux/arm64` Debian 13 (выбран) [пользователь].** Буферизованный AirPlay 2 с быстрой реакцией на старт, паузу и перемотку. На разделе `/data` колонки свободно ~485 МБ **[проверка]**, поэтому компиляция на самой колонке исключена: бинари собираются в CI в релиз и скачиваются в `./setup` с проверкой SHA-256, а в rootfs ставятся только runtime-библиотеки из `apt`.
3. **Чистый Go-ресивер без chroot (отброшен).** Зрелой открытой реализации AirPlay 2 на Go нет; поддержка криптографии, таймингов и разных версий iOS/macOS в `shairport-sync` несравнимо надёжнее.

## Что делает пользователь и поведение

### Включение, имя и обнаружение

- В веб-панели и Android-приложении на вкладке «Настройки» есть раздел «AirPlay»: переключатель вкл/выкл, имя колонки, статус текущей сессии (кто подключён, играет ли, текущий трек) и кнопка «Отключить» **[пользователь, решение]**.
- По умолчанию после установки AirPlay включён, имя — «LibreStation» **[решение]**. Состояние (`on`, `name`) сохраняется в `/data/local/tmp/voice/data/airplay.json` и переживает перезапуск `voiced` и колонки **[решение]**.
- Колонка объявляется в mDNS (`_airplay._tcp` / `_raop._tcp`) через `avahi-daemon` внутри chroot. На колонке порт UDP 5353 уже делят `mdnsd`, `voiced` и `soloist`, а порты PTP 319 и 320 свободны **[проверка]**.
- Подключение с iPhone/iPad/Mac проходит без PIN и пароля по умолчанию **[решение]**.

### Один источник музыки за раз

В `voice/cmd/voiced/source.go` логика одного активного источника обобщается с двух (`fromSoloist`, `fromPhone`) до трёх (`fromSoloist`, `fromPhone`, `fromAirPlay`) **[решение]**:

- Заиграл AirPlay — `Spotify` (Soloist) и Bluetooth-телефон (если играли) получают паузу.
- Заиграл `Spotify` (с телефона, голосом, будильником) или Bluetooth-телефон — активная сессия AirPlay сразу разрывается (`DropSession` по D-Bus), чтобы источник на iPhone/Mac освободил вывод и не продолжал играть в фоне **[пользователь]**.
- Текущим источником для голосовых команд и кнопок панели считается тот, кто играл последним.
- Когда AirPlay-сессия завершается (`Active = false`), управление возвращается к Spotify (если Bluetooth-телефон в этот момент не играет) **[решение]**.

### Единая громкость

- `shairport-sync` запускается с `ignore_volume_control = "yes"` — цифровой PCM остаётся на 100%, а реальную громкость, как для Spotify и Bluetooth, задаёт усилитель TAS5825 через `volume.Sync` и `hw_master_volume` **[решение]**.
- **Работа без Soloist:** громкость колонки (`volume.Sync`) работает локально даже если Spotify Soloist не настроен или не в сети: `Set`, `Step` и колёсико сразу применяют громкость к усилителю (`Out`) и сохраняют её на диск, а при подключении Soloist (`EventConnected`) синхронизируют текущее значение в него **[пользователь]**.
- **Громкость при старте сессии AirPlay:** сохраняется **текущая громкость колонки** (как в Spotify): в первые ~3 с (`activeGrace`) после подключения AirPlay входящая начальная громкость клиента не принимается, а текущее значение `vol.Volume()` отправляется обратно в `shairport-sync`, чтобы телефон не оглушил комнату **[пользователь]**.
- **Ползунок громкости на iPhone/Mac (после стартового окна):** `voiced` получает изменение громкости AirPlay от `shairport-sync` (по D-Bus `org.gnome.ShairportSync` / `AirplayVolume` или через метаданные `pvol`, шкала AirPlay `-30..0` dB переводится в `0..100`, `-144` dB → `0`) и вызывает `volume.Sync.Set(v)` **[решение]**.
- Колёсико, голос («громче»/«тише») и панель: изменение `volume.Sync` отправляется обратно в `shairport-sync` (через D-Bus `AirplayVolume` / `SetAirplayVolume`), с защитой от зацикливания (echo window, аналогично `volume.Sync`), чтобы ползунок на iPhone/Mac не отскакивал назад **[решение]**.
- Когда AirPlay начинает играть (или просыпается после паузы), `voiced` дёргает `out.refresh(vol.Volume())`, чтобы вернуть усилитель на место после пробуждения Android `audioserver` **[решение]**.
- **Обязательная ранняя проверка на колонке:** сразу после сборки `shairport-sync` проверить в режиме AirPlay 2 с `ignore_volume_control = "yes"`, меняется ли D-Bus-свойство громкости при движении ползунка на iPhone/Mac и отражается ли запись обратно в интерфейсе `org.gnome.ShairportSync` **[решение]**.

### Голосовые команды, ассистент и будильник

- **Управление воспроизведением:** «стоп», «пауза», «продолжи», «дальше», «назад» (быстрые команды и ассистент), а также кнопки плеера в панели и Android-клиенте уходят в `shairport-sync` через D-Bus `org.gnome.ShairportSync.RemoteControl` (`Pause`, `Play`, `Next`, `Previous`) **[решение]**. Если источник (например, системный вывод macOS без Now Playing) не поддерживает команду, `shairport-sync`/источник её игнорирует — ошибка пишется в лог без падения `voiced`.
- **Ассистент:** пока ассистент слушает или отвечает, AirPlay **приглушается** (`duckGain = 0.2`) через собственный файл гейна у своего `aaudio_pipe` (`$S/airplay-gain`) **[решение]**. Это работает мгновенно для любого AirPlay-потока (включая YouTube и системный звук Mac) и не рвёт AirPlay-буфер.
- **Будильник и таймер:** при звонке `voiced` ставит AirPlay на паузу через `RemoteControl.Pause` и дополнительно выставляет `$S/airplay-gain` в `0` на время удержания усилителя (`hold`), а после остановки звонка возвращает гейн и возобновляет воспроизведение (`RemoteControl.Play`, если пауза была от нас) **[решение]**.
- **Эхоподавление:** поток AirPlay идёт через Android `AAudio` → `audioserver`, поэтому аппаратный/HAL референс (каналы 11–14) видит звук AirPlay так же, как Spotify; KWS и быстрые команды работают поверх музыки без доработок **[решение]**.

### Кольцо и экран (`ledd`)

- Когда играет AirPlay, экран показывает выбранный музыкальный режим (спектр/осциллограф/часы) так же, как при игре Spotify — через общее состояние `player.state = "playing"` **[решение]**.
- В `voice/internal/led/scene` добавляется состояние/слой AirPlay (приоритет на уровне Bluetooth, ниже ассистента и будильника): короткий кадр/текст при подключении/отключении сессии и спокойная светло-голубая/белая подсветка кольца при активной сессии, чтобы визуально отличать AirPlay от синего Bluetooth **[решение]**.

## Как устроено

### Сборка бинарей в CI (`.github/workflows/airplay-bins.yml`)

- Запускается на `ubuntu-24.04-arm` (нативный `arm64` раннер GitHub, без QEMU) внутри контейнера `debian:trixie` (`linux/arm64`), чтобы ABI и `glibc`/shared-библиотеки точно совпадали с rootfs колонки **[решение]**.
- Собирает из фиксированных версий (тегов/коммитов):
  1. `mikebrady/nqptp` (с обычной установкой без systemd-зависимостей на хосте).
  2. `mikebrady/shairport-sync` с флагами:
     `--with-airplay-2 --with-pa --with-avahi --with-ssl=openssl --with-soxr --with-dbus-interface --with-mpris-interface --with-metadata --with-pipe --sysconfdir=/etc`.
- Публикует в GitHub Release архив `airplay-bins-arm64.tar.gz` (содержащий `shairport-sync`, `nqptp` и версию сборки) + `SHA256SUMS` **[решение]**.
- Перед полной интеграцией в `voiced` выполняется короткая проверка `nqptp` + `shairport-sync` на ядре `4.9.113` колонки (убедиться, что `nqptp` не требует более нового ядра/сокетных опций и `avahi-daemon` без проблем стартует в chroot) **[решение]**.

### Аудио-тракт и процессы в chroot

`aaudio_pipe.c` не меняется **[решение]**:

- В `soloist/soloist.pa` добавляется второй `pipe-sink`:
  ```text
  load-module module-pipe-sink sink_name=airplay file=/tmp/airplay-out.fifo format=float32le rate=44100 channels=2 sink_properties=device.description=AirPlay
  ```
- В `soloist/soloist-service.sh`:
  - создаётся FIFO `$R/tmp/airplay-out.fifo` и запускается второй `supervise aaudio_pipe_ap sh -c "exec $S/aaudio_pipe 44100 $S/airplay-gain <> $R/tmp/airplay-out.fifo"`;
  - поднимаются `dbus-daemon --system --nofork --nopidfile` (сокет в `/run/dbus/system_bus_socket`, снаружи `$R/run/dbus/system_bus_socket`), `avahi-daemon --no-drop-root` (или без rlimits в chroot) и `nqptp`;
  - `shairport-sync` запускается/останавливается либо под супервизией (с управлением через конфиг/SIGUSR/процесс), либо прямо под управлением `voiced` через `chroot.sh` при `on=true` — **способ запуска остаётся на усмотрение строителя**, главное чтобы `TurnOn`/`TurnOff`/`SetName` не оставляли зомби и переживали перезапуск **[решение]**.
- В `shairport-sync.conf`: `output_backend = "pa"`, `pa = { server = "unix:/tmp/pulse.sock"; sink = "airplay"; }`, `general = { name = "..."; ignore_volume_control = "yes"; }`, `sessioncontrol = { allow_session_interruption = "yes"; session_timeout = 20; }`.
- В `soloist/stop.sh` добавляется остановка `shairport-sync`, `nqptp`, `avahi-daemon`, `dbus-daemon` и `aaudio_pipe` (оба экземпляра).
- В `setup export-rootfs` исключаются временные PID/сокеты из `/run/dbus` и `/run/avahi-daemon`, чтобы экспорт не ломался и не тащил runtime-состояние **[решение]**.

### Go-часть (`voice/internal/airplay` и `voiced`)

- Пакет `voice/internal/airplay`:
  - Использует `github.com/godbus/dbus/v5` (чистый Go, `CGO_ENABLED=0`), подключаясь к `$R/run/dbus/system_bus_socket` **[решение]**.
  - Подписывается на сигналы D-Bus от `org.gnome.ShairportSync` (`/org/gnome/ShairportSync`): активность сессии, статус воспроизведения, имя клиента, метаданные трека, громкость.
  - Отдаёт интерфейсы/методы: `State()`, `TurnOn()`, `TurnOff()`, `SetName(name)`, `Disconnect()` (`DropSession`), `Play()`, `Pause()`, `Next()`, `Prev()`, `SetVolume(v)`.
  - Если бинарей AirPlay на колонке нет (`shairport-sync` не установлен через `./setup`), `voiced` запускается как обычно, а в API возвращается `airplay: null` (и `features.airplay: false`), как для Bluetooth и будильников **[решение]**.
- В `voice/cmd/voiced/output.go` (или рядом): второй файл гейна `-airplay-gain-file /data/local/tmp/soloist/airplay-gain` — пишет `1` в норме, `duckF` при приглушении ассистентом, `0` при удержании усилителя будильником (`hold >= 0`) **[решение]**.

### REST API, веб-панель и Android-приложение

- `GET /api/v1/info`: `features.airplay` (`true`/`false`).
- `GET /api/v1/state`: объект `airplay` (или `null`, если не установлен):
  ```json
  {
    "on": true,
    "name": "LibreStation",
    "active": false,
    "playing": false,
    "client": "",
    "track": "",
    "error": ""
  }
  ```
- Эндпоинты:
  - `GET /api/v1/airplay`
  - `PATCH /api/v1/airplay` — `{"on": bool, "name": string}` (валидация имени как у Bluetooth: 1..64 символа, без управляющих символов)
  - `POST /api/v1/airplay/disconnect` — разрыв текущей AirPlay-сессии
- Обновить [docs/api.md](docs/api.md).
- Веб-панель ([voice/internal/daemon/ui/index.html](voice/internal/daemon/ui/index.html)) и Android-клиент ([android/](android/)):
  - Карточка «AirPlay» в «Настройках» (показывается, если `airplay != null`): переключатель вкл/выкл, поле «Имя» + кнопка «Сохранить», статус («Не подключён» / имя клиента / трек), кнопка «Отключить» при активной сессии.
  - Индикатор активного источника на главном экране или в статусе — при необходимости минимально (как для Bluetooth).

### Установка (`./setup`)

- В `voice/cmd/setup/steps.go` добавляется шаг «AirPlay 2 (`shairport-sync` + `nqptp`)» (`optional: true`):
  - проверяет наличие бинарей `/opt/airplay/shairport-sync`, `/opt/airplay/nqptp`, `avahi-daemon` в rootfs;
  - скачивает архив из GitHub Release по URL с проверкой `SHA256`, распаковывает в `$R/opt/airplay/`;
  - ставит runtime-зависимости в chroot через `apt-get install --no-install-recommends` и чистит `apt-get clean` / `/var/lib/apt/lists/*`, чтобы не тратить место на `/data`;
  - ставит D-Bus-политику для `org.gnome.ShairportSync` и базовый конфиг `/etc/shairport-sync.conf`.

## Вне работы

- Мультирум-синхронизация с другими AirPlay-колонками и настройка задержек под Apple Home **[пользователь]**.
- Видео/зеркалирование экрана (AirPlay Mirroring).
- HomeKit-спаривание и парольный доступ (если iOS не потребует его принудительно на проверке).
- Отдельный голосовой инструмент «включи/выключи AirPlay» (управление вкл/выкл делается через веб-панель, Android-приложение и API; при желании инструмент ассистента можно добавить позже без смены архитектуры) **[решение]**.

## Критерии готовности

На реальной колонке с iPhone или Mac:

1. После `./setup` и перезапуска сервисов колонка появляется в меню AirPlay как «LibreStation» (AirPlay 2), подключается без пароля и играет музыку/YouTube.
2. Старт, пауза и перемотка срабатывают с характерной для AirPlay 2 отзывчивостью; звук чистый без искажений от софтовой громкости.
3. Ползунок громкости на iPhone/Mac двигает громкость колонки (`volume.Sync` и усилитель), а колёсико, «громче»/«тише» и панель двигают ползунок AirPlay без скачков назад.
4. «Пауза», «продолжи», «дальше», «назад» (голосом и через панель/Android-приложение) управляют воспроизведением AirPlay.
5. Spotify, Bluetooth и AirPlay не играют одновременно ни в каком порядке.
6. Слово-триггер приглушает AirPlay на время слушания/ответа ассистента и возвращает громкость; будильник глушит/ставит на паузу AirPlay на время звонка и возвращает после.
7. Переключение вкл/выкл, смена имени и «Отключить» работают из веб-панели и Android-приложения; состояние сохраняется после перезапуска.
8. `go test ./...`, `go vet ./...` и unit-тесты Android-приложения проходят.
