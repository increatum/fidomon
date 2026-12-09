# fidomon

Статусное табло FidoNet-узла на Intel Edison (SparkFun OLED Block, SSD1306,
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

## Бэкенды

`BACKEND=` в `fidomon.cfg` выбирает, с каким софтом узла работает табло:

- `binkd` (по умолчанию) — Mystic BBS + binkd (Edison #1).
- `monode` — momail (мейлер) + avocado (BBS). Статус, mute и rescan берутся
  через HTTP API momail (`/api/status`, `/api/control` на 127.0.0.1);
  `api_token`/`api_port` читаются из `MONODE_CFG` (`node.yaml`).

Неизвестное значение `BACKEND` → предупреждение в stderr, остаётся binkd.

## Экраны (стрелки Left/Right листают)

0. **Node** — адрес узла, статус BBS (mystic/avocado), число файлов во
   входящих (`IN`), статус мейлера. В режиме monode ещё аптайм momail и
   время до следующего скана (или `MUTED`); `api --`, если API не отвечает.
1. **Link** — статус мейлера, время последней сессии (`last`; binkd — из
   `LINK_LOG`, monode — из `recent_sessions` API), адрес аплинка (бегущая строка)
2. **Sys**  — CPU/RAM/температура
3. **Net**  — wlan0 IP, SSID (только wifi-сервис connman), адрес ZeroTier
   (`zt*`), уровень сигнала

## Меню (Center открывает, B закрывает)

- Poll now — исходящий звонок аплинку:
  - binkd: `binkd -c -p -P <uplink>@fidonet <binkd.cfg>`
  - monode: `momail -c <MONODE_CFG> -q <uplink>` от пользователя `monode`
    (poll-файл в outbound должен принадлежать владельцу; звонит сам демон)
- Mute / Unmute, Rescan, Reload cfg — **только monode**, через `/api/control`
  (`mute`/`unmute`, `force_scan`, `reload_config`)
- Backup — запускает `fido-backup` в фоне (без подтверждения)
- Restore — требует подтверждения (A = да), запускает `fido-restore` в фоне
- Services — статус BBS и мейлера: up/DN
- Network — текущий wlan0 IP
- Info — адрес узла
- Reboot — требует подтверждения (A = да, любая другая = отмена)
- Power off — требует подтверждения
- Exit — закрыть меню

Backup/Restore/Poll пишут вывод в `$LOG_DIR/{backup,restore,poll}.log`
через non-blocking `spawn_job()` (`fork()+setsid()+execvp()`, без shell) —
UI не виснет, даже если сам скрипт зависнет. Одновременно работает только
одно задание (повторное нажатие → `busy`). Если `LOG_DIR` недоступен,
задание всё равно запускается, но без лога (на экране `no log dir!`).
Ошибки запуска (нет бинарника, нет пользователя `monode`) пишутся в тот же
лог. Задания переживают stop/restart `fidomon.service` (`KillMode=process`).

`binkd -c -p -P` (client-only, poll, quit-when-empty) не конфликтует с
уже запущенным `binkd.service` за bind на 24554 — сервис держит только
сервер-часть, клиентский вызов идёт отдельным короткоживущим процессом.

Вызовы API momail идут через `curl -K -` (параметры и токен — через stdin,
в `ps` токен не виден), таймаут 1 с. Если API не ответил, фоновый опрос
статуса повторяется не чаще раза в 30 с, чтобы зависший momail не тормозил UI.

## Конфигурация

Параметры читаются из `/etc/fidomon/fidomon.cfg` (формат `KEY=VALUE`, см.
`fidomon.cfg.sample` в этом репозитории):

| Ключ | Назначение |
|---|---|
| `NODE_ADDR`   | адрес узла |
| `UPLINK_ADDR` | аплинк для Poll now и экрана Link |
| `BACKEND`     | `binkd` или `monode` |
| `BINKD_CFG`   | конфиг binkd для poll (binkd) |
| `MONODE_CFG`  | `node.yaml` momail (monode) |
| `LINK_LOG`    | лог binkd для `last` (binkd; по умолчанию `/srv/log/binkd.log`) |
| `LOG_DIR`     | куда писать логи backup/restore/poll |

Реальный `fidomon.cfg` узел-специфичен
и в git не хранится — он входит в `fido-backup`/`fido-restore` (SD-карта,
переживает перепрошивку eMMC). CLI-флаг `-c <path>` переопределяет путь к
конфигу, остальные флаги (`-a`, `-f`, `-i`, `-t`) переопределяют отдельные
значения поверх файла. `-s N` — стартовый экран (0–3), для отладки.

## Таймауты простоя

- `IDLE_CLOCK_MS` = 60 000 мс (1 мин) — переход на экран-скринсейвер (часы)
- `IDLE_OFF_MS` = `IDLE_CLOCK_MS` + 600 000 мс (ещё 10 мин) — гасим панель
  (сон); первое нажатие после сна только будит экран, не выполняет действие

## Сборка

```
gcc -O2 -static -o fidomon fidomon.c
```

Используется в составе Yocto-слоя `meta-fido` (рецепт `fidomon_git.bb`),
собирается на хосте g4 в контейнере `golded-build`.

## История критичных багов

- До исправления в декабре 2026: код использовал стандартные линуксовые
  макросы `KEY_ENTER`(28)/`KEY_A`(30)/`KEY_B`(48) из `<linux/input.h>`.
  Реальные коды кнопок A/B/Center на этой плате — 104/109/288. Совпадение
  было только у Up/Down/Left/Right (103/108/105/106), поэтому навигация по
  статус-экранам работала, а открытие меню по Center — никогда. Исправлено
  явными числовыми константами `BTN_*`.
- При переносе проекта на GitHub (декабрь 2026) по ошибке была закоммичена
  устаревшая локальная копия без пунктов Backup/Restore — те уже были
  добавлены ранее тем же днём прямо на сборочном хосте, но не сохранены в
  git. Восстановлено из истории сессии; впредь git — единственный источник
  истины для кода, а не live-правки на хосте сборки.
