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

**Что делает HolubVPN.** Заворачивает твой интернет-трафик в то, что для сети выглядит
как **видеозвонок VK** (TURN-реле звонков — в белом списке), и выводит его на **твой
собственный VPS**, который уже отдаёт тебя в открытый интернет. Для провайдера это
«тяжёлый звонок», а не VPN.

**Два режима (один переключатель в приложении):**

- **Прямой** — обычный WireGuard прямо на твой VPS. Быстрый; для обычной сети.
- **Через звонок** — WireGuard, спрятанный внутри звонка VK. Переживает
  whitelist-шатдауны; требует живого звонка (капчу решает человек).

**Приложения:** **macOS** и **Android** — с переключателем режима, **сплит-туннелем**
(российские сервисы/приложения идут напрямую, мимо VPN) и **флажком страны** выхода.

**Чего НЕ скрывает.** Содержимое зашифровано в несколько слоёв, но **сам факт туннеля**
(устойчиво тяжёлый «звонок») виден трафик-анализу. Шифрование защищает *что* ты
передаёшь, а не *факт* работы туннеля. Отдельно клиент по умолчанию шлёт
**cover-трафик** вверх по туннелю: шумовые датаграммы того же DTLS-кадра, что и
настоящие пакеты, чтобы исходящее направление меньше выдавало «тихий аплинк»
браузинга. Это маскировка *рисунка* трафика, не ещё один слой шифрования; сервер
после расшифровки эти пакеты молча отбрасывает. Сервер по умолчанию ещё и
ограничивает исходящий трафик **3 Мбит/с на клиента**, чтобы поток оставался
в конверте обычного видеозвонка.

---

## Установка и настройка

Весь путь: подними сервер на VPS → поставь приложение → впиши пару значений → подключись.

### 1. Сервер на VPS (режим «Прямой» — проще всего)

Самый быстрый путь — kernel-WireGuard напрямую (без звонка и капчи):

```sh
# на VPS: приватный ключ сервера + файл пиров (пока пустой — добавишь ключ телефона)
./server -genkey                                  # → приватный + публичный ключ сервера
echo '<публичный ключ устройства> 10.6.0.2/32' > peers
echo '<приватный ключ сервера>' > wg.key
sudo WG_KEY=wg.key WG_PEERS=peers WG_PUBLIC=1 \
  ./scripts/kernel-exit-setup.sh up               # wg0 на :51820 + SSRF-фильтр + NAT + порт
```

Один `wg0` обслуживает и «Прямой» (публичный порт), и «Через звонок» (DTLS-релей по
loopback) — общие пиры, один выход.

### 2. Приложение

**macOS** — Wails-приложение ([`desktop/`](desktop/)) + привилегированный хелпер
([`cmd/desktop`](cmd/desktop/)): `wireguard-go` на реальном `utun`, весь трафик
устройства. GUI (под юзером) запускает хелпер (под root) одним admin-промптом.

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@v2.10.1
./scripts/build-desktop.sh                 # → desktop/build/bin/HolubVPN.app
open desktop/build/bin/HolubVPN.app
```

**Android** — нативное приложение ([`android/`](android/README.md), Kotlin +
`VpnService`, Go-ядро через gomobile `.aar`): WireGuard на tun, весь трафик устройства.

```sh
./scripts/build.sh aar                      # gomobile .aar (arm64 + armeabi-v7a)
cd android && ./gradlew assembleDebug       # → APK (targetSdk 37); перекинь на телефон и поставь
# release (R8 + своя подпись из keystore.properties): ./gradlew assembleRelease
```

### 3. Настройка и подключение

1. Открой **⚙ Настройки** в приложении.
2. Сгенерируй **ключ устройства** (кнопка), скопируй его публичную половину и добавь
   её в `peers` сервера (шаг 1) с адресом `10.6.0.2/32`.
3. Впиши в разделе **«Прямой режим»**:
   - **endpoint** — `<IP VPS>:51820`;
   - **server public key** — публичный ключ сервера (hex).
4. Сохрани → на главном выбери режим **«Прямой»** → **Подключить** (разреши VPN).

Готово: кнопка станет зелёной «● Connected» и покажет флажок страны выхода.

**Сплит-туннель** (российские сервисы напрямую, мимо VPN):

- **macOS** — тумблер «Российские сервисы напрямую»: весь RU-трафик (полная
  RU-гео-база + домены из [`desktop/ru-direct.txt`](desktop/ru-direct.txt)) идёт мимо
  туннеля.
- **Android** — Настройки → «Приложения мимо VPN»: отмечаешь приложения (банки,
  госуслуги, VK…), и они идут напрямую даже при включённом VPN.

> Доп. на Android: настраиваемый DNS, IPv6-leak-guard (`::/0` заворачивается в
> туннель), секреты и приватный WG-ключ в Keystore. На macOS системного VPN-ключика
> в менюбаре нет — его даёт только Network Extension; наш подход (`wireguard-go` на
> `utun`) работает, но без этого значка.

---

## Архитектура

TURN-серверы за звонками VK — в белом списке (одобренному приложению они нужны).
Они форвардят UDP на **один** привязанный к аллокации пир — если это VPS в открытом
интернете, реле становится «ступенькой» наружу из белого списка. Реле пропускает
только то, что похоже на WebRTC-медиа, поэтому всё заворачивается в **DTLS** (им
оборачиваются настоящие звонки). Внутри DTLS бежит **WireGuard**: клиент — на нём,
выход на VPS терминирует WireGuard и выпускает трафик в интернет.

```
client A (WG key A) ─DTLS─► TURN relay #1 ─┐
                                           │
                                           ├──► VPS :56000 — различает клиентов по WG-pubkey
                                           │    key A → пир 10.6.0.2
client B (WG key B) ─DTLS─► TURN relay #2 ─┘    key B → пир 10.6.0.3
                                                общий выход (-exit):  userspace netstack │ kernel wg0+nft   ─►  интернет
```

Креды для реле берём из дескриптора join'а реального звонка
(`turn_server {username, credential, urls}`), который достаётся REST-цепочкой VK/OK
(`get_anonym_token` → `getAnonymousToken` → `anonymLogin` → `joinConversationByLink`).
Чтобы получить per-call токен, раз в ~10 минут нужно пройти проверку VK «я не робот» —
**человеком** (она решается в браузере). turnvpn сам капчу **не** решает.

### Серверный выход — сменный (`-exit`)

Идентичность клиента = его WireGuard-pubkey и развязана с транспортом, поэтому
**выход можно менять, не трогая клиента и протокол** (carrier один и тот же):

```
          DTLS (взаимный PSK)  ─►  идентичность клиента = WG-pubkey
                                          │
                 ┌────────────────────────┴────────────────────────┐
      -exit userspace (по умолчанию)                  -exit kernel (вариант B)
   ┌───────────────────────────────┐          ┌───────────────────────────────┐
   │ internal/wggw                 │          │ internal/kernelexit           │
   │  gVisor-netstack (userspace)  │          │  релей WG-датаграмм в ядро     │
   │  → net.Dial (явный фильтр)    │          │  → wg0 (kernel WireGuard)      │
   │                               │          │  → nftables: MASQUERADE        │
   │  non-root · SSRF-safe         │          │    + egress-фильтр (анти-SSRF) │
   │  ~2–5 МБ/клиент               │          │  пиры: reconcile по SIGHUP     │
   │                               │          │  ~0.2 МБ/клиент · нужен root    │
   └───────────────┬───────────────┘          └───────────────┬───────────────┘
                   └───────────►  открытый интернет  ◄─────────┘
```

**Защита от SSRF (на обоих выходах).** Клиент диктует `host:port`, поэтому выход
обязан не дать туннелю достучаться до самого VPS и его внутренней сети. userspace —
фильтрует цель в `net.Dial` ([`internal/wggw/guard.go`](internal/wggw/guard.go):
loopback, RFC1918, link-local, cloud-metadata `169.254.169.254`, multicast
заблокированы); kernel — nftables egress-дропом тех же диапазонов (в
[`scripts/kernel-exit-setup.sh`](scripts/kernel-exit-setup.sh), обязателен). Это
закрывает open-proxy/SSRF в хост VPS. Детали варианта B — в `docs/kernel-exit.md`.

### Безопасность данных в DTLS-пакетах

Каждая датаграмма туннеля — вложенность слоёв, снаружи внутрь:

```
TURN ChannelData          — адресация реле; неотличимо от WebRTC-медиа
  └ DTLS 1.2 record       — AEAD ChaCha20-Poly1305, ECDHE-PSK (взаимная аутентификация)
      └ WireGuard         — Noise/ChaCha20-Poly1305: второй шифр + маршрутизация
          └ IP-пакеты     — TCP/UDP приложения (веб обычно сам по себе TLS/HTTPS,
                            end-to-end до реального сайта)
```

- **Взаимная аутентификация.** Обе стороны знают секрет (`-secret` /
  `TURNVPN_SECRET`), cipher — **ECDHE-PSK**: хендшейк проходит, только если обе
  стороны вывели один ключ. Поэтому чужой без секрета не прикинется VPS'ом для
  клиента (**нет MITM**) и не использует VPS как открытый прокси. Вместо единого
  секрета сервер может принять **keyring** per-client идентичностей (`-keyring` +
  `-identity` у клиента) с отзывом. См. `internal/authdtls`.
- **Конфиденциальность + целостность.** `ECDHE-PSK-WITH-CHACHA20-POLY1305` — AEAD:
  каждая запись зашифрована и защищена от подмены; эфемерный ECDHE даёт **forward
  secrecy**. Реле, провайдер и любой на пути видят только шифротекст.
- **Маскировка.** DTLS — ровно то, во что обёрнуто WebRTC-медиа, поэтому реле его
  форвардит; сырые байты data plane реле молча дропает.
- **WireGuard внутри** добавляет собственную взаимную аутентификацию по ключам и
  второй шифр, и маршрутизирует IP-пакеты до выхода.

**Эшелонированная защита.** Поверх недоверенного реле трафик зашифрован в несколько
слоёв: внешний DTLS (ECDHE-PSK) + внутренний WireGuard (ключи), а для веба ещё и
HTTPS — третья, аутентифицированная TLS-сессия end-to-end до самого сайта. Адрес
назначения в открытую виден только собственному VPS.

### Компоненты

- `cmd/client` — локальный SOCKS5-прокси (CONNECT + UDP ASSOCIATE); поверх DTLS/TURN
  поднимает WireGuard и диалит через него. `-peer` через запятую — ротация выходов.
- `cmd/server` — на VPS: терминирует DTLS и гоняет WireGuard-выход (`wggw`).
- `cmd/desktop` — хелпер macOS-приложения: `wireguard-go` на `utun`, сменный транспорт.
- `internal/okapi`, `internal/vkapi` — REST-цепочка VK/OK, дающая креды `turn_server`.
- `internal/wgbind` — `conn.Bind`: WireGuard поверх carrier-`net.Conn` (DTLS/TURN).
- `internal/wggw` — серверный WG-выход (по умолчанию): gvisor-netstack + форвардеры.
- `internal/kernelexit` — выход `-exit kernel`: релей в ядро (`wg0` + nft MASQUERADE).
- `internal/wgengine` — ядро десктоп-клиента: WireGuard на реальном tun, сменный bind.
- `internal/authdtls` — взаимная PSK-аутентификация DTLS (ECDHE-PSK); единый секрет
  или per-client keyring с отзывом.
- `internal/carrier` — установка несущего слоя (креды → TURN Allocate → PSK-DTLS).
- `internal/labcall` — вход в комнату turnlab как WebRTC-участник (сигналинг + ICE).
- `internal/vkpeer` — вход в звонок VK как участник SFU (`-vk-peer`); стек
  `vchat`/`vkcall`/`wt*` восстановлен из истории Vector 2.
- `internal/captcha` — пользовательский добытчик кредов (с решением капчи). **Не часть
  ядра**; turnvpn сам капчу не решает.

### CLI-клиент (`cmd/client`, SOCKS5)

Помимо приложений есть headless-клиент: поднимает локальный **SOCKS5 на
`127.0.0.1:1080`** (его указываешь в браузере как SOCKS5-прокси с remote DNS).

```sh
TURNVPN_SECRET='<секрет>' TURN_CALL_TOKEN='<call-token>' \
TURNVPN_WG_KEY='<приватный ключ клиента>' TURNVPN_WG_SERVER_PUB='<публичный ключ сервера>' \
./client -peer <IP_VPS>:56000 -vk-link <токен из vk.ru/call/join/...> -wg-addr 10.6.0.2
```

Тот же клиент умеет любой TURN-сервер, без звонка VK. Тогда `-vk-link` не нужен:

```sh
TURNVPN_SECRET='<секрет>' \
TURNVPN_WG_KEY='<приватный ключ клиента>' TURNVPN_WG_SERVER_PUB='<публичный ключ сервера>' \
./client -peer <IP_VPS>:56000 \
  -turn-server <host>:3478 -turn-user '<username>' -turn-pass '<password>' \
  -wg-addr 10.6.0.2
```

Приложения macOS и Android тоже принимают свой TURN: в настройках режима «через звонок» заполни TURN host:port, username и password. Пустые поля оставляют прежний путь через звонок VK. Трафик устройства по-прежнему идёт в туннель: на macOS и Android это весь трафик, у CLI — SOCKS5 на `127.0.0.1:1080`.

### Участник звонка: туннель внутри своей сессии

Клиент входит в комнату как WebRTC-участник. Для turnlab туннель
WireGuard-over-DTLS едет **внутри** того же PeerConnection (datachannel
`turnvpn`), а не отдельной TURN-аллокацией с permission на адрес выхода.
С точки зрения coturn у turnvpn одна аллокация, пир реле — relay-кандидат
второго участника (`172.18.0.2:<порт реле>`), как у обычного звонка.

```
client (turnvpn) --ICE/TURN--> coturn <--ICE/TURN-- labexit (turnvpn-exit)
        \                                           /
         \---- datachannel turnvpn (DTLS/WG) ------/
                                                    |
                                                    v
                                            cmd/server :56000
                                            (локальный UDP, не пир TURN)
```

`cmd/labexit` — второй участник комнаты. Он принимает datachannel и
перекладывает датаграммы на локальный `cmd/server`. Адрес `:56000` остаётся
на петле/LAN выхода и **не** становится TURN peer.

**Лаборатория turnlab:**

```sh
# turnlab: make up
./server -listen 127.0.0.1:56000 -secret '<секрет>' -wg-key server.wg.key -wg-peers peers
./labexit -lab-url http://127.0.0.1:8080 -peer 127.0.0.1:56000

TURNVPN_WG_KEY='<приватный ключ клиента>' TURNVPN_WG_SERVER_PUB='<публичный ключ сервера>' \
./client -lab-url http://127.0.0.1:8080 -lab-room lab -lab-name turnvpn \
  -lab-exit-name turnvpn-exit -secret '<секрет>' -wg-addr 10.6.0.2
```

Проверка сторожа: в `ps` coturn у username клиента пиры только адрес реле и
порты `49160–49200`. Чужого `…:56000` нет, `call-guard` не пишет
`foreign-peer`. `curl --socks5-hostname 127.0.0.1:1080 https://example.com`
должен открыться.

`-turn-server` рядом с `-lab-url` оставляет старый путь: пир в комнате есть,
туннель идёт отдельной аллокацией на указанные креды — этот путь сторож
по-прежнему видит как foreign-peer. Cover-трафик на in-call пути сохраняется
(те же DTLS-датаграммы внутри datachannel). Прямой WG-режим не менялся.

**Звонок VK.** `-vk-peer` по-прежнему входит как участник SFU, но туннель
внутри звонка VK **не делается**. Лабораторный журнал уже зафиксировал:
SFU не даёт прозрачный байтовый datachannel до своего VPS (канал `animoji`
эфемерный, серверные кадры, инъекции не доходят). Обход через вторую
аллокацию на VPS как раз то, что ловит call-guard. Путь VK без `-lab-url`
остаётся прежним REST→TURN→VPS и для сторожа выглядит как чужой пир реле.

На macOS `-lab-url` тоже поднимает in-call туннель (нужен `labexit` в той же
комнате). Android пока ходит старым путём TURN→VPS.

QUIC/HTTP-3 и прочий UDP идут через туннель наравне с TCP. DNS резолвится на VPS.
**Флаги:** `-peer a,b` — несколько выходов (ротация); `-shape` на клиенте — исходящий
шейп (по умолчанию без лимита); на сервере `-shape` — **per-client** потолок
исходящего трафика (по умолчанию **`3mbit`**, `-shape off` снимает лимит; то же
через `TURNVPN_SHAPE`); `-cover 512kbit` — целевой битрейт исходящего cover-трафика
(по умолчанию **включён**, `512kbit`; `-cover 0` или `-cover off` выключает; то же
через `TURNVPN_COVER`); `-cover-jitter 0.3` — дрожание интервалов cover
(по умолчанию `0.3`, `0`/`off` выключает; `TURNVPN_COVER_JITTER`);
`-keyring`/`-identity` — per-client DTLS-доступ;
`-turn-server` / `-turn-user` / `-turn-pass` — свой TURN вместо кредов звонка VK;
`-lab-url` / `-lab-room` / `-lab-name` — войти в комнату turnlab как участник;
`-vk-peer` — войти в звонок VK как WebRTC-участник.

### Cover-трафик (маскировка рисунка, не содержимого)

Настоящий видеозвонок почти симметричен: обе стороны постоянно шлют медиа.
Туннель при браузинге обычно «кривой»: вниз много, вверх почти тишина (запросы и
ACK). Наблюдатель, который не может прочитать DTLS, всё равно видит этот рисунок.

Поэтому клиент в режиме «через звонок» **по умолчанию** добивает тихие исходящие
паузы cover-датаграммами. Они идут тем же путём, что и данные (TURN ChannelData →
DTLS), снаружи неотличимы от обычных записей туннеля. После расшифровки на сервере
у них служебная метка (не тип WireGuard); сервер их **отбрасывает** и не отдаёт
ни в WireGuard, ни в интернет. Размеры пакетов плавают в диапазоне WebRTC-медиа
(~80–1200 байт), интервалы чуть дрожат, а генератор **подстраивается** под уже
идущий аплинк: если клиент и так шлёт достаточно, cover отступает.

Cover не зависит от источника TURN-кредов: и путь через звонок VK, и явный
`-turn-server` несут cover в режиме «через звонок». Пустой `-turn-server`
оставляет прежнее поведение VK.

Это исследовательская мера против анализа *паттерна*. Она не прячет сам факт
длинного «звонка» и не заменяет шифрование.

| Ручка | Где | По умолчанию |
|------|-----|----------------|
| `-cover` / `TURNVPN_COVER` | `cmd/client`, `cmd/desktop` (`-mode call`), JSON `"cover"` | `512kbit` (вкл.) |
| `-cover 0` / `-cover off` | то же | выкл. |
| `-cover-jitter` / `TURNVPN_COVER_JITTER` | `cmd/client`, `cmd/desktop`, JSON `"cover_jitter"` | `0.3` (±30%) |
| `-cover-jitter 0` / `off` | то же | ровный интервал, без дрожания |
| Android `Start` / `StartWithTURN` | ядро `mobile` | всегда `512kbit` и jitter `0.3`, отдельного тумблера пока нет |
| сервер | `cmd/server` | всегда отбрасывает cover после DTLS; отдельной ручки нет |

### Потолок исходящего трафика сервера

Сервер по умолчанию ограничивает, сколько данных он **отдаёт каждому клиенту**:
token-bucket на `3mbit` с запасом примерно на 1 секунду. 3 Мбит/с — середина
диапазона обычного видеозвонка (примерно 2–5 Мбит/с для 720p–1080p): туннель
остаётся узким и похожим на медиапоток, но интерактивный трафик ещё живой.
Лимит **на клиента**, а не на весь процесс: два клиента получают по 3 Мбит/с
каждый. Пакеты не дропаются — отправитель ждёт жетоны. Handshake, cookie reply
и keepalive WireGuard проходят без ожидания, чтобы шейп не рвал туннель и не
голодал control plane. Cover на этом пути уже отброшен и бюджет не тратит.

Работает на обоих выходах: userspace шейпит в `wgbind`, kernel — на записи в
DTLS-carrier. Прямой режим (голый WireGuard на `:51820`) этот лимит не использует.

| Ручка | Где | По умолчанию |
|------|-----|----------------|
| `-shape` / `TURNVPN_SHAPE` | `cmd/server` | `3mbit` (вкл., per-client) |
| `-shape 0` / `-shape off` | `cmd/server` | без лимита |
| `-shape 2mbit` | `cmd/client` | пусто = без лимита (клиентский исходящий шейп) |

Совместимость: реальные WireGuard-пакеты не переписываются. Старый сервер без
фильтра отдаёт cover в WireGuard, а тот отбрасывает неизвестный тип — туннель
жив. Старый клиент cover не шлёт; новый сервер просто нечего отбрасывать.
Прямой режим (голый WireGuard на `:51820`) cover не использует.

## Статус

Vector 1 (TURN-реле + DTLS + **WireGuard**) **работает end-to-end**, включая macOS и
Android: реальный HTTPS-браузинг и QUIC/HTTP-3 выходят через VPS по инфраструктуре VK
из белых списков. Data plane — **WireGuard** и на десктопе, и в Android/macOS-ядре;
старый KCP/smux/tun2socks удалён. Харденинг: взаимная аутентификация (секрет или
per-client keyring), SSRF-guard на выходе, IPv6-leak-guard, секреты в Keystore.
Полная история — в `PLAN.md` и `LAB.md`.

---

## English

**HolubVPN is a VPN that hides your traffic inside a "VK call" and egresses it through
your own server — so you stay online even when only a whitelist is reachable.**

> **Personal research / educational project.** Moving data under active whitelist
> conditions at up to **~25 Mbit/s** is a side effect.

### Overview

During whitelist-only shutdowns, only approved addresses (e.g. VK calls) work, and a
normal VPN can't get through. HolubVPN wraps your traffic in what looks like a **VK
video call** (the call TURN relays are whitelisted) and egresses it through **your own
VPS**. Two modes, one toggle: **Direct** (plain WireGuard to your VPS, fast) and
**Through a call** (WireGuard hidden inside a VK call, survives shutdowns). Apps for
**macOS** and **Android**, with a **split tunnel** (keep Russian services/apps direct)
and an **exit-country flag**. It does **not** hide the tunnel's existence — sustained
heavy "call" traffic is visible to traffic analysis; encryption protects *what* you
send, not *that* you tunnel. Call mode also sends **cover traffic** upstream by
default (same DTLS framing as real packets) so the client→server direction looks
less like a silent browsing uplink; the server drops those datagrams after decrypt.
`-cover 0` / `TURNVPN_COVER=off` disables it. `-cover-jitter` (default `0.3`)
controls interval wobble. The server caps each client's egress at **3 Mbit/s**
by default (`-shape` / `TURNVPN_SHAPE`; `-shape off` disables). The shaper
paces rather than drops, and lets WireGuard handshake/keepalive packets through
immediately.

### Install & set up

1. **Server (VPS), Direct mode:** `sudo WG_KEY=wg.key WG_PEERS=peers WG_PUBLIC=1
   ./scripts/kernel-exit-setup.sh up` brings up `wg0` on `:51820` with the SSRF
   filter, NAT and an open port.
2. **App:** macOS — `./scripts/build-desktop.sh` → `HolubVPN.app`; Android —
   `./scripts/build.sh aar` then `cd android && ./gradlew assembleDebug` → APK
   (targetSdk 37).
3. **Configure:** in Settings, generate this device's key (add its public half to the
   server's `peers` with `10.6.0.2/32`), then under "Direct mode" set the endpoint
   (`<VPS>:51820`) and the server public key (hex). Save → pick **Direct** → Connect.

**Split tunnel:** macOS — "Russian services direct" (full RU geo list +
[`desktop/ru-direct.txt`](desktop/ru-direct.txt) domains bypass the tunnel); Android —
Settings → "Apps outside the VPN" (tick banks, gov apps, etc.). Android also has
configurable DNS and an IPv6 leak guard. (macOS shows no menu-bar VPN key — that needs
a Network Extension.)

**Join as a call participant.** With `-lab-url`, the CLI joins the turnlab room
and carries WireGuard/DTLS inside the `turnvpn` datachannel to `cmd/labexit`.
The exit's `:56000` is a local UDP hop, not a TURN permission, so call-guard
sees only the other participant's relay candidate. `-turn-server` still opens
the older separate allocation. VK `-vk-peer` can appear as an SFU participant,
but an in-call byte tunnel to the owner's VPS is not feasible: the SFU does
not forward an arbitrary datachannel there.

### How it works

The TURN servers behind VK's calls are whitelisted. They forward UDP to one bound
peer — make that peer your VPS and the relay becomes a stepping stone out of the
whitelist. The relay only forwards WebRTC-media-looking packets, so everything is
wrapped in **DTLS**; inside it runs **WireGuard**, terminated by the VPS exit.

```
TURN ChannelData          — relay addressing; indistinguishable from WebRTC media
  └ DTLS 1.2 record       — AEAD ChaCha20-Poly1305, ECDHE-PSK (mutually authenticated)
      └ WireGuard         — Noise / ChaCha20-Poly1305: a second cipher + routing
          └ IP packets    — the app's TCP/UDP (web is itself TLS/HTTPS end-to-end)
```

- **Mutual auth (ECDHE-PSK):** without the shared secret an attacker can neither MITM
  the client nor use the VPS as an open proxy; or use a per-client keyring with
  revocation (`internal/authdtls`).
- **Confidentiality + integrity + forward secrecy** of the tunneled bytes; the relay
  and ISP see only ciphertext.
- **Disguise:** DTLS is what WebRTC media is wrapped in, so the relay forwards it.
- **SSRF guard (both exits):** the exit filters loopback / RFC1918 / link-local /
  cloud-metadata `169.254.169.254` targets ([`internal/wggw/guard.go`](internal/wggw/guard.go)
  for userspace; an nftables egress drop in
  [`scripts/kernel-exit-setup.sh`](scripts/kernel-exit-setup.sh) for kernel), so the
  tunnel can't reach the VPS host or its internal network.

**Server exit is pluggable** (`-exit userspace|kernel`): the client's identity is its
WireGuard key, decoupled from the transport, so the exit swaps without touching the
client. Relay creds come from a real call's join descriptor via the VK/OK REST chain;
the per-call token needs VK's "not a robot" check solved **by a human** in a browser —
turnvpn does **not** solve captchas. See `PLAN.md` / `LAB.md` for the full history and
`docs/kernel-exit.md` for the kernel exit.
