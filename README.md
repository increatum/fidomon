# fidomon

Статусное табло FidoNet-узла monode на Intel Edison (SparkFun OLED Block, SSD1306,
64×48 px, 1bpp, SPI `fb_ssd1306`) и джойстике gpio-keys.

## Железо

- Экран: SSD1306 controller, Linux driver `fb_ssd1306` (fbtft, staging),
  framebuffer `/dev/fb0`, 64×48, buswidth 8, SPI5.
- Ввод: джойстик `/dev/input/event0` (`gpio-keys`, name "Joystick").
  Реальные коды событий (читать `KEY=` битовую маску в
  `/proc/bus/input/devices`, НЕ полагаться на стандартные `KEY_ENTER` и
  подобные из `<linux/input.h>` — они не совпадают с тем что шлёт плата):

  | Кнопка | event code |
  |---|---|
  | Up     | 103 |
  | A      | 104 |
  | Left   | 105 |
  | Right  | 106 |
  | Down   | 108 |
  | B      | 109 |
  | Center (Enter) | 288 |

## Что показывает

Табло узла **monode**: мейлер momail, BBS avocado (поддержка binkd/Mystic
удалена вместе с версией на C — она в истории git до ветки `go-port`).
Статус, mute, rescan и poll идут через HTTP API momail (`/api/status`,
`/api/control`); порт, токен и адрес API берутся из `node.yaml`.

### Экраны (стрелки Left/Right листают)

0. **Node** — адрес узла, аптайм momail, статус BBS (avocado), число файлов
   в secure inbound (`IN`), статус мейлера (`MAIL`), время до следующего скана
   (`scan 42s`), `MUTED` (инверсно) или `api --`, если API не отвечает.
1. **Link** — состояние мейлера (`idle` / `busy N` — идущие сессии / `off`),
   время последней *успешной* сессии (`last HH:MM`, местное; старше суток —
   `Nd`), аплинк (бегущая строка), BinkP-порт, длина outbound-очереди.
2. **Sys** — аптайм, load average, память, свободно на `/`.
3. **Net** — IP wlan0, SSID (только подключённый wifi-сервис connman),
   адрес ZeroTier (`zt*`), уровень сигнала со шкалой.

### Меню (Center открывает, B закрывает)

- Poll now — подменю со всеми `links[]` из node.yaml (и `UPLINK_ADDR`
  первым, если задан): Center на адресе ставит `queue_poll` (normal, как
  `momail -q`) через API, poll-файл создаёт сам momail со своим владельцем
  outbound; подменю остаётся открытым, B или Back — назад в меню
- Mute / Unmute, Rescan (`force_scan`), Reload cfg (`reload_config`)
- Backup — `fido-backup` в фоне (без подтверждения)
- Restore — подтверждение (A = да), `fido-restore -R` в фоне: восстановление
  и перезагрузка (Wi-Fi, fstab и ZT identity подхватываются только после неё)
- Services — статус avocado и momail: up/DN
- Network — IP wlan0
- Info — адрес узла
- Reboot, Power off — подтверждение (A = да, любая другая = отмена)
- Exit

Ответ API показывается коротко (`poll queued`, `API down`, `API token?`,
`no api`); подробности — в журнале (`journalctl -u fidomon`). Нажатие
закрывает сообщение.

Backup/Restore пишут вывод в `$LOG_DIR/{backup,restore}.log`. Одновременно
работает только одно задание (повторное нажатие → `busy`). Если `LOG_DIR`
недоступен, задание всё равно запускается, но без лога (`no log dir!`);
если не нашёлся сам скрипт — `start fail`, причина в логе. Задания
переживают stop/restart `fidomon.service` (`KillMode=process`).

Ничего на экране не ждёт сети или внешних команд: API momail и системные
данные (systemctl, connmanctl) опрашиваются в фоне с таймаутами, пока
экран не спит; зависший momail не подвешивает табло.

## Конфигурация

`/etc/fidomon/fidomon.cfg` (формат `KEY=VALUE`, см. `fidomon.cfg.sample`):

| Ключ | Назначение | По умолчанию |
|---|---|---|
| `MONODE_CFG`  | `node.yaml` узла | `/etc/monode/node.yaml` |
| `NODE_ADDR`   | адрес на экране | `node.addresses[0]` |
| `UPLINK_ADDR` | аплинк на экране LINK и первый в Poll now | первый `links[]` с блоком `mailer` |
| `LOG_DIR`     | логи backup/restore | `/srv/log` |

Из `node.yaml` (как его читает momail; плоский `config.yaml` momail тоже
понимается): `node.addresses`, `links`, `paths.secure_inbound` (или
`mailer.secure_inbound`; относительный путь — от каталога файла),
`mailer.port`, `mailer.api_port`, `mailer.api_token`, `mailer.api_listen`.
Файл перечитывается при изменении (после Reload cfg, restore, смены токена).
Без `api_port` API нет: на экране `api --`, действия меню — `no api`.

Реальный `fidomon.cfg` узел-специфичен и в git не хранится — он входит в
`fido-backup`/`fido-restore` (SD-карта, переживает перепрошивку eMMC).

Флаги: `-c <path>` — другой конфиг (явно указанный обязан читаться),
`-a <addr>` — адрес узла, `-f <dev>` / `-i <dev>` — framebuffer и джойстик,
`-s N` — стартовый экран (0–3), `-t` — тестовый режим: кадры в терминал,
клавиши: стрелки, Enter = Center, `a`, `b`, `q` = выход.

## Таймауты простоя

- `idleClock` = 1 мин — переход на экран-скринсейвер (часы плавают по экрану)
- `idleOff` = `idleClock` + 10 мин — гасим панель (сон); фоновые опросы
  стоят; первое нажатие после сна только будит экран, не выполняет действие

## Сборка

Go ≥ 1.23, без cgo — статический бинарник, на узле ничего ставить не надо:

```
make            # 64-bit (GOARCH=amd64), бинарник ./fidomon
make GOARCH=386 # для 32-bit образа Edison (uname -m: i686)
make test       # тесты на amd64 и 386
```

Проверка без железа: `go run . -t -c fidomon.cfg -s 1` (Linux).

Используется в составе Yocto-слоя `meta-fido` (рецепт `fidomon_git.bb`),
собирается на хосте g4 в контейнере `golded-build`.

## Релизы (готовые бинарники)

GitHub Actions (`.github/workflows/build.yml`, как у momail): на каждый push
в `main` и PR — gofmt, vet, тесты (amd64 с `-race` и 386) и сборка; на тег
`v*` — ещё и GitHub Release:

| Файл | Для |
|---|---|
| `fidomon-linux-amd64.tar.gz` | 64-bit образ Edison (`uname -m`: `x86_64`) |
| `fidomon-linux-386.tar.gz`   | 32-bit образ (`i686`) |
| `SHA256SUMS`                 | контрольные суммы (для `SRC_URI[...sha256sum]`) |

В архиве каталог `fidomon-linux-<arch>/`: статический `fidomon`,
`fidomon.service`, `fidomon.cfg.sample`, `README.md`, `LICENSE`.
Версия вшита: `fidomon -version`. Тег с дефисом (`v0.2.0-rc1`) — pre-release.

Выпустить версию:

```
git tag v0.1.0 && git push origin v0.1.0
```

### Рецепт Yocto: бинарник из релиза вместо сборки

Шаблон `recipes-fido/fidomon/fidomon-bin_0.1.0.bb` для `meta-fido`
(суммы — из `SHA256SUMS` релиза; Go в образе и на хосте сборки не нужен):

```
SUMMARY = "FidoNet node status panel (prebuilt)"
LICENSE = "MIT"
LIC_FILES_CHKSUM = "file://LICENSE;md5=43f8c6b1491f69058b223f8aed22d20c"

FIDOMON_ARCH = "${@ {'x86_64': 'amd64'}.get(d.getVar('TARGET_ARCH'), '386')}"
SRC_URI = "https://github.com/increatum/fidomon/releases/download/v${PV}/fidomon-linux-${FIDOMON_ARCH}.tar.gz;name=${FIDOMON_ARCH}"
SRC_URI[amd64.sha256sum] = "<из SHA256SUMS>"
SRC_URI[386.sha256sum]   = "<из SHA256SUMS>"
S = "${WORKDIR}/fidomon-linux-${FIDOMON_ARCH}"

inherit systemd
SYSTEMD_SERVICE:${PN} = "fidomon.service"
RCONFLICTS:${PN} = "fidomon"
INSANE_SKIP:${PN} += "already-stripped ldflags"

do_install() {
    install -Dm0755 ${S}/fidomon ${D}${bindir}/fidomon
    install -Dm0644 ${S}/fidomon.service ${D}${systemd_system_unitdir}/fidomon.service
}
```

## История критичных багов

- До исправления в декабре 2026: код использовал стандартные линуксовые
  макросы `KEY_ENTER`(28)/`KEY_A`(30)/`KEY_B`(48) из `<linux/input.h>`.
  Реальные коды кнопок A/B/Center на этой плате — 104/109/288. Совпадение
  было только у Up/Down/Left/Right (103/108/105/106), поэтому навигация по
  статус-экранам работала, а открытие меню по Center — никогда. Исправлено
  явными числовыми константами `BTN_*` (в Go — `Btn*` в `input.go`).
- При переносе проекта на GitHub (декабрь 2026) по ошибке была закоммичена
  устаревшая локальная копия без пунктов Backup/Restore — те уже были
  добавлены ранее тем же днём прямо на сборочном хосте, но не сохранены в
  git. Восстановлено из истории сессии; впредь git — единственный источник
  истины для кода, а не live-правки на хосте сборки.
