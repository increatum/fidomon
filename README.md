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

## Экраны (стрелки Left/Right листают)

0. **Node** — адрес узла, аптайм, диск
1. **Link** — статус binkd / последний полл
2. **Sys**  — CPU/RAM/температура
3. **Net**  — сетевой статус, бегущая строка для длинных значений

## Меню (Center открывает, B закрывает)

0. Poll mail — `systemctl restart binkd`
1. Mystic status — показать up/down
2. IP — текущий wlan0 IP
3. Node address — показать адрес узла
4. Reboot — требует подтверждения (A = да, любая другая = отмена)
5. Power off — требует подтверждения
6. Exit — закрыть меню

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
