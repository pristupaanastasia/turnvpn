<p align="center">
  <img src="docs/assets/holubvpn.png" width="120" alt="HolubVPN" />
</p>

<h1 align="center">HolubVPN</h1>

<p align="center">
  <b>VPN, который прячет твой трафик внутри «звонка VK» и выводит его через твой
  собственный сервер — чтобы оставаться в сети даже когда открыт только белый список.</b>
</p>

> **Личный исследовательский / учебный проект.** Возможность передавать данные
> в условиях включённых белых списков со скоростью до **~25 Мбит/с** — побочный эффект.

---

## Обзор

**Проблема.** При «суверенных» отключениях интернет оставляют только к адресам из
белого списка (например, звонки VK). Обычный VPN в такой сети не пройдёт — его порт
не в списке, а трафик не похож на разрешённый.

**Что делает HolubVPN.** Заворачивает интернет-трафик в то, что для сети выглядит
как **видеозвонок VK** (TURN-реле звонков — в белом списке), и выводит его на **твой
собственный VPS**. Для провайдера это «тяжёлый звонок», а не VPN.

**Два режима (один переключатель в приложениях):**

- **Прямой** — обычный WireGuard прямо на публичный `wg0` VPS (`:51820`). Быстрый;
  для обычной сети. Cover-трафик и DTLS здесь не используются.
- **Через звонок** — WireGuard внутри DTLS. Транспорт до VPS:
  - TURN-креды из живого звонка VK (капчу проходит человек);
  - свой TURN (`host:port` + username/password), без звонка VK;
  - лаборатория turnlab: клиент входит в комнату как WebRTC-участник, туннель едет
    в datachannel `turnvpn` до `cmd/labexit`.

**Приложения:** **macOS** (Wails + привилегированный хелпер) и **Android**
(Kotlin + `VpnService`). Оба несут весь трафик устройства, умеют сплит-туннель и
показывают флажок страны выхода. Headless CLI поднимает локальный SOCKS5.

В режиме «через звонок» клиент по умолчанию шлёт **cover-трафик** вверх по
туннелю; сервер после расшифровки эти пакеты молча отбрасывает. Сервер по
умолчанию ограничивает исходящий трафик **3 Мбит/с на клиента**.

История решений и негативных результатов — в [`PLAN.md`](PLAN.md) и [`LAB.md`](LAB.md).

---

## Архитектура

TURN-серверы за звонками VK — в белом списке. Они форвардят UDP на **один**
привязанный к аллокации пир. Если этот пир — VPS в открытом интернете, реле
становится ступенькой наружу из белого списка. Реле пропускает только то, что
похоже на WebRTC-медиа, поэтому полезная нагрузка заворачивается в **DTLS**.
Внутри DTLS бежит **WireGuard**.

```
Прямой режим
  устройство ── WireGuard UDP ──► VPS wg0 :51820 ──► интернет

Через звонок (VK REST или свой TURN)
  клиент ─DTLS─► TURN ─► VPS :56000 (cmd/server) ─► WireGuard-выход ─► интернет

Через звонок (turnlab, in-call)
  client --ICE/TURN--> coturn <--ICE/TURN-- labexit
          \                                  /
           \---- datachannel turnvpn -------/
                                             |
                                             v
                                     cmd/server :56000
                                     (локальный UDP, не пир TURN)
```

Несколько клиентов различаются на сервере по WireGuard-pubkey. Один `wg0` может
обслуживать и прямой режим (публичный порт), и режим «через звонок» (DTLS-релей
по loopback) — общие пиры, один выход.

### Слои датаграммы (режим «через звонок»)

```
TURN ChannelData / datachannel   — адресация реле или лабораторного звонка
  └ DTLS 1.2 record              — AEAD ChaCha20-Poly1305, ECDHE-PSK
      └ [cover | WireGuard]      — cover помечается после расшифровки и дропается
          └ IP-пакеты            — TCP/UDP/QUIC приложения
```

- **Взаимная аутентификация.** Обе стороны знают секрет (`-secret` /
  `TURNVPN_SECRET`), cipher — `ECDHE-PSK-WITH-CHACHA20-POLY1305`. Без секрета
  чужой не завершит хендшейк. Вместо единого секрета сервер может принять
  **keyring** (`-keyring` + `-identity` у клиента): строка `identity secret`,
  отзыв = удалить строку. См. `internal/authdtls`.
- **Конфиденциальность + целостность + forward secrecy** внешнего DTLS; внутри —
  свой Noise/ChaCha20-Poly1305 у WireGuard.
- **Маскировка.** DTLS — то, во что обёрнуто WebRTC-медиа, поэтому реле его
  форвардит.

### Серверный выход (`-exit`)

Идентичность клиента = его WireGuard-pubkey и не зависит от транспорта, поэтому
выход можно менять, не трогая клиента. Схема ниже — путь режима «через звонок»:
после DTLS сервер отбрасывает cover и отдаёт WireGuard выбранному выходу.
Прямой режим идёт сразу на публичный `wg0 :51820` и `-exit` не использует.

```
   DTLS (взаимный PSK) ─► drop cover ─► WG-датаграммы
                                          │
                          идентичность клиента = WG-pubkey
                          исходящий шейп по умолчанию 3mbit на клиента
                                          │
                 ┌────────────────────────┴────────────────────────┐
      -exit userspace (по умолчанию)                  -exit kernel (вариант B)
   ┌───────────────────────────────┐          ┌───────────────────────────────┐
   │ internal/wggw                 │          │ internal/kernelexit           │
   │  gVisor-netstack (userspace)  │          │  релей WG-датаграмм в ядро    │
   │  → net.Dial (явный фильтр)    │          │  → wg0 (kernel WireGuard)     │
   │  шейп в wgbind                │          │  → nftables: MASQUERADE       │
   │  non-root · SSRF-safe         │          │    + egress-фильтр (анти-SSRF)│
   │  ~2–5 МБ/клиент               │          │  шейп на записи в DTLS        │
   │                               │          │  пиры: reconcile по SIGHUP    │
   │                               │          │  ~0.2 МБ/клиент · нужен root  │
   └───────────────┬───────────────┘          └───────────────┬───────────────┘
                   └───────────►  открытый интернет  ◄─────────┘
```

| | `-exit userspace` (по умолчанию) | `-exit kernel` |
|---|---|---|
| WireGuard | `wireguard-go` + gVisor netstack (`internal/wggw`) | ядро `wg0` (`internal/kernelexit`) |
| Исходящие соединения | явный `net.Dial` с SSRF-фильтром | kernel NAT + nftables |
| Root | не нужен | нужен (интерфейс + nft) |
| ОС | любая, где собирается Go-сервер | Linux |
| Память | ~2–5 МБ/клиент | ~0.2 МБ/клиент |

**SSRF.** Клиент задаёт `host:port` назначения. Userspace-выход режет loopback,
RFC1918/ULA, link-local (включая `169.254.169.254`), multicast и unspecified
([`internal/wggw/guard.go`](internal/wggw/guard.go)) и диалит уже проверенный IP.
Kernel-выход сам политику не применяет: обязателен nftables-дроп из
[`scripts/kernel-exit-setup.sh`](scripts/kernel-exit-setup.sh). Подробности —
[`docs/kernel-exit.md`](docs/kernel-exit.md).

### Cover-трафик

Настоящий видеозвонок почти симметричен; туннель при браузинге обычно «кривой»
(вниз много, вверх почти тишина). В режиме «через звонок» клиент **по умолчанию**
добивает тихие исходящие паузы cover-датаграммами того же DTLS-кадра. После
расшифровки у них 4-байтовая метка, которая не является типом WireGuard; сервер
их отбрасывает и не отдаёт ни в WireGuard, ни в интернет.

Размеры плавают в диапазоне ~80–1200 байт, интервалы дрожат, генератор
подстраивается под уже идущий аплинк. Это маскировка *рисунка*, не ещё один слой
шифрования. Прямой режим cover не шлёт.

Совместимость: реальные WireGuard-пакеты не переписываются. Старый сервер без
фильтра отдаёт cover в WireGuard, а тот отбрасывает неизвестный тип. Старый
клиент cover не шлёт.

### Потолок исходящего трафика сервера

Сервер по умолчанию ограничивает, сколько данных он отдаёт **каждому** клиенту:
token-bucket `3mbit` с запасом примерно на 1 секунду. Пакеты не дропаются —
отправитель ждёт жетоны. Handshake, cookie reply и keepalive WireGuard проходят
без ожидания. Cover на этом пути уже отброшен и бюджет не тратит.

Userspace шейпит в `wgbind`, kernel — на записи в DTLS-carrier. Прямой режим
(голый WireGuard на `:51820`) этот лимит не использует. На клиенте `-shape`
по-прежнему опционален и по умолчанию выключен.

---

## Компоненты

| Путь | Роль |
|---|---|
| `cmd/server` | VPS: DTLS `:56000`, cover-фильтр, userspace- или kernel-выход |
| `cmd/client` | CLI: локальный SOCKS5 (`CONNECT` + UDP ASSOCIATE) поверх WG/DTLS |
| `cmd/desktop` | macOS-хелпер: `wireguard-go` на `utun`, нужен root |
| `cmd/labexit` | второй участник turnlab: datachannel → локальный `cmd/server` |
| `desktop/` | Wails GUI HolubVPN; конфиг в `~/.holubvpn/config.json` |
| `mobile/` | gomobile API: `Start`, `StartWithTURN`, `StartDirect`, `Stop` |
| `android/` | Kotlin-приложение HolubVPN |
| `internal/carrier` | TURN Allocate → PSK-DTLS |
| `internal/wgbind` | WireGuard `conn.Bind` поверх carrier + token-bucket |
| `internal/wggw` | userspace-шлюз |
| `internal/kernelexit` | релей в kernel `wg0` |
| `internal/wgengine` | полноустройственный туннель; tun/маршруты сейчас только на macOS |
| `internal/wgclient` | WG на gVisor + `DialContext` для CLI SOCKS5 |
| `internal/cover` | генерация и отбрасывание cover |
| `internal/authdtls` | ECDHE-PSK, единый секрет или keyring |
| `internal/vkapi`, `internal/okapi` | REST-цепочка VK/OK до `turn_server` |
| `internal/labcall` | вход в комнату turnlab |
| `internal/vkpeer` | присутствие в звонке VK как участник SFU (`-vk-peer`) |
| `internal/captcha` | запасной добытчик VK-кредов для CLI, если нет `-token`; вне coverage gate |

Полный список пакетов — каталог [`internal/`](internal/).

**Звонок VK и `-vk-peer`.** `-vk-peer` входит как участник SFU и держит
сигналинг, но туннель внутри звонка VK **не делается**: SFU не форвардит
произвольный datachannel до своего VPS. Рабочий путь VK без `-lab-url` —
REST → TURN → VPS. In-call туннель есть только у turnlab, где второй участник
(`labexit`) свой. Android ходит путём TURN → VPS; `-lab-url` на Android нет.

**Капча.** Приложения не решают капчу сами: человек проходит проверку VK, токен
подхватывается. CLI с `-vk-link` и без `-token` вызывает `internal/captcha`
(локальная страница/`internal/captcha`, запасной ручной шаг в браузере). Для
`-vk-peer` токен обязателен.

---

## Сборка

Нужен Go, заявленный в [`go.mod`](go.mod) (`go 1.27`). Сервер и CLI — чистый Go
(`CGO_ENABLED=0`).

```sh
# сервер + CLI (linux/amd64) и Termux-клиенты (linux/arm64, linux/arm)
./scripts/build.sh              # → dist/

# только Android/Termux CLI
./scripts/build.sh android

# gomobile .aar (arm64 + arm); нужны gomobile, ANDROID_HOME и NDK
./scripts/build.sh aar          # → android/app/libs/turnvpn.aar

# macOS GUI + хелпер; нужен Wails CLI v2.10.1
go install github.com/wailsapp/wails/v2/cmd/wails@v2.10.1
./scripts/build-desktop.sh      # → desktop/build/bin/HolubVPN.app
```

Локально без скрипта:

```sh
go build -o server ./cmd/server
go build -o client ./cmd/client
go build -o labexit ./cmd/labexit
go build -o turnvpn-desktop ./cmd/desktop
```

Ключи WireGuard:

```sh
./server -genkey     # private + public
./client -genkey
turnvpn-desktop -genkey   # "<privHex> <pubHex>", без root
```

---

## Сервер на VPS

### Userspace-выход (по умолчанию, без root)

```sh
./server -genkey
# peers: "<pubkey клиента> 10.6.0.2/32"
./server -listen 0.0.0.0:56000 -secret '<секрет>' \
  -wg-key server.wg.key -wg-peers peers
```

Сервер слушает DTLS на UDP `:56000`. Для режима «через звонок» этот порт должен
быть достижим с TURN-реле (или с `labexit` в лаборатории). Userspace-выход сам
режет SSRF-цели.

Несколько клиентов: либо общий `-secret`, либо `-keyring` с строками
`identity secret`. На клиенте тогда указывают `-identity`.

### Kernel-выход и прямой режим

Один `wg0` обслуживает прямой WireGuard и kernel-релей «через звонок»:

```sh
echo '<приватный ключ сервера>' > wg.key
echo '<публичный ключ устройства> 10.6.0.2/32' > peers
sudo WG_KEY=wg.key WG_PEERS=peers WG_PUBLIC=1 \
  ./scripts/kernel-exit-setup.sh up
# затем:
sudo ./server -exit kernel -listen 0.0.0.0:56000 -secret '<секрет>' \
  -wg-port 51820 -wg-if wg0 -wg-peers peers
```

`WG_PUBLIC=1` (по умолчанию) открывает `:51820` для прямых клиентов.
`WG_PUBLIC=0` оставляет `wg0` только для call-релея на loopback.
Скрипт ставит MASQUERADE и SSRF-дроп; без него `-exit kernel` запускать нельзя.
Пиры из `-wg-peers` сервер сверяет с `wg0` при старте и по `SIGHUP`.

Снять kernel-выход: `sudo ./scripts/kernel-exit-setup.sh down`.

По умолчанию сервер шейпит исходящий трафик каждого клиента на `3mbit`.
Снять лимит: `-shape off` или `TURNVPN_SHAPE=off`.

В репозитории нет systemd-юнита: процесс нужно запускать тем способом, который
принят на конкретном VPS. Секреты в git не класть (`.env` в `.gitignore`).

---

## Клиенты

### macOS (HolubVPN.app)

GUI работает от пользователя и один раз запускает `turnvpn-desktop` через
admin-prompt. Конфиг: `~/.holubvpn/config.json`. Системного значка VPN в менюбаре
нет — его даёт только Network Extension; здесь `wireguard-go` на `utun`.

1. Собери `./scripts/build-desktop.sh` и открой `HolubVPN.app`.
2. В Настройках сгенерируй ключ устройства и добавь публичную половину в `peers`.
3. **Прямой:** endpoint `<VPS>:51820` и публичный ключ сервера.
4. **Через звонок:** peer `<VPS>:56000`, DTLS-секрет, публичный ключ сервера,
   ссылка на звонок и call token — либо свой TURN host/user/password.
5. Подключись. Сплит «Российские сервисы напрямую» пускает мимо туннеля RU-гео
   (`ipdeny` aggregated zone, кэш `~/.holubvpn/ru-geo.zone`) и домены из
   [`desktop/ru-direct.txt`](desktop/ru-direct.txt).

Хелпер можно запустить вручную (`sudo turnvpn-desktop -mode direct|call ...`).
Полноустройственный tun в `internal/wgengine` реализован только на macOS.

### Android

Подробности — [`android/README.md`](android/README.md).

```sh
ANDROID_HOME=<SDK> ./scripts/build.sh aar
cd android && ./gradlew assembleDebug
# release: ./gradlew assembleRelease
# подпись — keystore.properties (storeFile, storePassword, keyAlias, keyPassword);
# без файла release подписывается debug-ключом
```

`minSdk 24`, `targetSdk 37`, ABI `arm64-v8a` и `armeabi-v7a`. При первом запуске
приложение само создаёт пару WG-ключей. Секреты и приватный ключ — в
`EncryptedSharedPreferences`, бэкап выключен. DNS по умолчанию `1.1.1.1`.
IPv6 заворачивается в туннель (`::/0`). Сплит — Настройки → приложения мимо VPN.
Call MTU `1280`, direct MTU `1420`. Cover в call-режиме всегда включён
(`512kbit`, jitter `0.3`); отдельного тумблера нет.

Termux-альтернатива: `./scripts/build.sh android` → `dist/turnvpn-client-android-arm64`,
SOCKS5 на `127.0.0.1:1080`.

### CLI (`cmd/client`, SOCKS5)

Слушает `127.0.0.1:1080`. DNS резолвится через туннель. `-peer a,b` ротирует
выходы. Креды TURN живут ~10 минут; CLI переподнимает туннель каждые `-refresh`
(по умолчанию 8m), кроме in-call lab-пути.

Звонок VK (человек заранее получил call token):

```sh
TURNVPN_SECRET='<секрет>' TURN_CALL_TOKEN='<call-token>' \
TURNVPN_WG_KEY='<приватный ключ клиента>' TURNVPN_WG_SERVER_PUB='<публичный ключ сервера>' \
./client -peer <IP_VPS>:56000 -vk-link <токен из vk.ru/call/join/...> -wg-addr 10.6.0.2
```

Свой TURN, без звонка VK:

```sh
TURNVPN_SECRET='<секрет>' \
TURNVPN_WG_KEY='<приватный ключ клиента>' TURNVPN_WG_SERVER_PUB='<публичный ключ сервера>' \
./client -peer <IP_VPS>:56000 \
  -turn-server <host>:3478 -turn-user '<username>' -turn-pass '<password>' \
  -wg-addr 10.6.0.2
```

Проверка: `curl --socks5-hostname 127.0.0.1:1080 https://example.com`.

### Лаборатория turnlab

```sh
./server -listen 127.0.0.1:56000 -secret '<секрет>' -wg-key server.wg.key -wg-peers peers
./labexit -lab-url http://127.0.0.1:8080 -peer 127.0.0.1:56000

TURNVPN_WG_KEY='<приватный ключ клиента>' TURNVPN_WG_SERVER_PUB='<публичный ключ сервера>' \
./client -lab-url http://127.0.0.1:8080 -lab-room lab -lab-name turnvpn \
  -lab-exit-name turnvpn-exit -secret '<секрет>' -wg-addr 10.6.0.2
```

На macOS `lab_url` / `-lab-url` тоже поднимает in-call туннель (нужен `labexit`
в той же комнате). `-turn-server` рядом с `-lab-url` оставляет старый путь:
отдельная TURN-аллокация на указанные креды.

---

## Конфигурация

Битрейт: `512kbit`, `3mbit`, `256kbps` или голое число в бит/с. Для cover и
серверного `-shape` значения `0` / `off` / `false` / `no` / `disable` /
`disabled` выключают функцию; у серверного `-shape` ещё принимается `unlimited`.

### `cmd/server`

| Флаг / env | По умолчанию | Смысл |
|---|---|---|
| `-listen` | `0.0.0.0:56000` | UDP для DTLS |
| `-secret` / `TURNVPN_SECRET` | — | единый DTLS-PSK |
| `-keyring` / `TURNVPN_KEYRING` | — | файл `identity secret`; вместо или вместе с секретом нужен один из двух |
| `-wg-key` | — | файл hex-ключа; если пусто, `TURNVPN_WG_KEY` — сам ключ |
| `-wg-peers` / `TURNVPN_WG_PEERS` | — | файл `pubkey allowed-ip` |
| `-mtu` | `1280` | внутренний MTU |
| `-idle` | `150s` | закрыть туннель без пакетов от клиента |
| `-shape` / `TURNVPN_SHAPE` | `3mbit` на клиента | `off` снимает лимит |
| `-exit` | `userspace` | `userspace` или `kernel` |
| `-wg-port` | `51820` | kernel: порт `wg0` на localhost |
| `-wg-if` | `wg0` | kernel: интерфейс для reconcile пиров |
| `-genkey` | — | напечатать пару WG-ключей |

Cover сервер всегда отбрасывает; отдельного флага нет.

### `cmd/client`

| Флаг / env | По умолчанию | Смысл |
|---|---|---|
| `-listen` | `127.0.0.1:1080` | SOCKS5 |
| `-peer` | — | `host:port` или список через запятую |
| `-vk-link` | — | токен из `vk.ru/call/join/<token>` |
| `-vk-peer` | `false` | войти в звонок VK как WebRTC-участник |
| `-token` / `TURN_CALL_TOKEN` | — | per-call guest token |
| `-app-key` | `CGMMEJLGDIHBABABA` | публичный OK `application_key` |
| `-turn-server` / `TURNVPN_TURN_SERVER` | — | свой TURN; тогда VK не нужен |
| `-turn-user` / `TURNVPN_TURN_USER` | — | обязательно вместе с `-turn-server` |
| `-turn-pass` / `TURNVPN_TURN_PASS` | — | обязательно вместе с `-turn-server` |
| `-lab-url` | — | turnlab URL; вход в комнату как пир |
| `-lab-room` | `lab` | комната turnlab |
| `-lab-name` | `turnvpn` | имя клиента в комнате |
| `-lab-relay` | `true` | ICE только через lab TURN |
| `-lab-exit-name` | `turnvpn-exit` | имя `labexit` в комнате |
| `-secret` / `TURNVPN_SECRET` | — | DTLS-PSK, обязателен |
| `-identity` | — | identity для server keyring |
| `-wg-key` / `TURNVPN_WG_KEY` | — | приватный WG-ключ клиента |
| `-wg-server-pub` / `TURNVPN_WG_SERVER_PUB` | — | публичный WG-ключ сервера |
| `-wg-addr` | `10.6.0.2` | адрес клиента в туннеле |
| `-mtu` | `1280` | внутренний MTU |
| `-refresh` | `8m` | переустановка до истечения TURN-кредов |
| `-shape` | пусто = без лимита | исходящий шейп CLI |
| `-cover` / `TURNVPN_COVER` | `512kbit` | `off` выключает |
| `-cover-jitter` / `TURNVPN_COVER_JITTER` | `0.3` | `off`/`0` — без дрожания |
| `-genkey` | — | пара WG-ключей |

Нужен один источник транспорта: `-vk-link`, `-lab-url` или `-turn-server`.

### `cmd/desktop` и JSON GUI

Хелпер читает флаги или `-config` JSON. GUI пишет те же ключи в
`~/.holubvpn/config.json`. Пустые `mtu`/`wg_addr` становятся `1420` и
`10.6.0.2/32`.

| JSON / флаг | По умолчанию | Смысл |
|---|---|---|
| `mode` / `-mode` | `direct` | `direct` или `call` |
| `wg_key`, `wg_server_pub`, `wg_addr`, `mtu` | см. выше | ключи и tun |
| `endpoint` | — | direct: `VPS:51820` |
| `peer`, `secret`, `identity` | — | call: DTLS-выход |
| `vk_link`, `token`, `app_key` | — | call через VK |
| `turn_server`, `turn_user`, `turn_pass` | пусто = путь VK | свой TURN |
| `lab_url`, `lab_room`, `lab_name`, `lab_relay` | relay `true` | turnlab |
| `vk_peer` | `false` | участник SFU VK |
| `split_ru` | `false` | только GUI: RU мимо туннеля |
| `bypass`, `bypass_cidrs` | — | ручной split хелпера |
| `cover` / `-cover` / `TURNVPN_COVER` | `512kbit` | call-mode cover |
| `cover_jitter` / `-cover-jitter` / `TURNVPN_COVER_JITTER` | `0.3` | jitter cover |

GUI не показывает поля cover/jitter: пустые ключи оставляют умолчания ядра.
Env хелпера: `TURNVPN_WG_KEY`, `TURNVPN_WG_SERVER_PUB`, `TURNVPN_SECRET`,
`TURNVPN_TURN_PASS`, `TURNVPN_COVER`, `TURNVPN_COVER_JITTER`.
Служебные флаги GUI: `-stopfile`, `-statusfile`. Бинарник хелпера ищется по
`HOLUBVPN_DESKTOP_BIN`, рядом с приложением, в `Contents/Resources/`,
`~/go/bin` и `PATH`.

### `cmd/labexit`

| Флаг | По умолчанию |
|---|---|
| `-lab-url` | `http://127.0.0.1:8080` |
| `-lab-room` | `lab` |
| `-lab-name` | `turnvpn-exit` |
| `-client-name` | `turnvpn` |
| `-peer` | `127.0.0.1:56000` |
| `-lab-relay` | `true` |

### Kernel-setup env

`WG_KEY` и `WG_PEERS` обязательны для `up`. Остальное: `WG_IF=wg0`,
`WG_PORT=51820`, `WG_ADDR=10.6.0.1/24`, `WG_SUBNET=10.6.0.0/24`,
`WG_PUBLIC=1`, `EGRESS_IF` (иначе default route), `NFT_TABLE=turnvpn`.

### `.env.example`

Файл — шаблон для ручных TURN-проб (`TURN_USER`, `TURN_PASS`, `TURN_REALM`) и
напоминание про `TURNVPN_COVER`. Клиенты и сервер `.env` сами не читают:
переменные нужно экспортировать в окружение. Живые креды в git не коммитить.

---

## Тесты

```sh
go test ./...
go test -race ./...
```

Живой сигналинг turnlab (если лаборатория поднята):

```sh
LABCALL_LIVE_URL=http://127.0.0.1:8080 go test ./internal/labcall -run TestLiveTurnlabSignaling
```

В репозитории есть [`.githooks/pre-push`](.githooks/pre-push): перед push гоняет
`go test` с покрытием и отклоняет push, если тесты упали или суммарное покрытие
ниже **70%**. `internal/captcha` из подсчёта исключён. Хук срабатывает, только
если `core.hooksPath` указывает на `.githooks`. Аварийный обход:
`git push --no-verify`.

Покрытие одного прогона:

```sh
go test -coverpkg="$(go list ./... | grep -v '/internal/captcha$' | paste -sd, -)" \
  -coverprofile=cover.out ./...
go tool cover -func=cover.out | tail -1
```

---

## Документация

- [`android/README.md`](android/README.md) — сборка и запуск Android-клиента
- [`docs/kernel-exit.md`](docs/kernel-exit.md) — kernel-выход, nftables, SIGHUP
- [`PLAN.md`](PLAN.md) — стадии исследования и что уже закрыто
- [`LAB.md`](LAB.md) — лабораторный журнал, включая негативные результаты
- [`desktop/README.md`](desktop/README.md) — шаблон Wails; сборка приложения —
  `scripts/build-desktop.sh`

---

## English

**HolubVPN (`turnvpn`) is a VPN that can carry traffic inside a VK-call-like
path and egress it through your own server.**

> **Personal research / educational project.** Moving data under active whitelist
> conditions at up to **~25 Mbit/s** is a side effect.

Direct mode is plain WireGuard to
the VPS `wg0` port. Call mode wraps WireGuard in mutually authenticated DTLS
(ECDHE-PSK) and reaches the server through a VK TURN relay, an explicit TURN
server, or a turnlab in-call datachannel bridged by `cmd/labexit`. VK
`-vk-peer` can join the SFU as a participant, but an in-call byte tunnel to the
owner's VPS is not available: the SFU does not forward an arbitrary datachannel
there.

Apps exist for **macOS** and **Android**, with a mode toggle, split tunnel, and
exit-country flag. The CLI exposes SOCKS5 on `127.0.0.1:1080`. The server
listens for DTLS on `:56000` and exits through userspace (`-exit userspace`,
default, non-root, SSRF-safe) or kernel WireGuard (`-exit kernel`, needs
`scripts/kernel-exit-setup.sh`).

Call mode sends **cover traffic** upstream by default (`512kbit`, jitter
`0.3`). The server drops those datagrams after DTLS decrypt. The server also
caps each client's egress at **3 Mbit/s** by default (`-shape` /
`TURNVPN_SHAPE`; `-shape off` disables). The shaper paces rather than drops and
lets WireGuard handshake/keepalive packets through immediately.

Build with `./scripts/build.sh`, `./scripts/build.sh aar`, and
`./scripts/build-desktop.sh`. Test with `go test ./...`. The optional
`.githooks/pre-push` gate requires 70% coverage excluding `internal/captcha`.
See `PLAN.md`, `LAB.md`, `android/README.md`, and `docs/kernel-exit.md`.
