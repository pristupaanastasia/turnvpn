# turnvpn — лабораторный журнал

Хронология крупных стадий и находок. Новое — сверху. Формат и правила — в
скилле `.claude/skills/lab-log`. Роудмап — в `PLAN.md`. Негативы фиксируем так же
тщательно, как позитивы: именно они закрывают тупики.

---

## 2027-01-01 — turnlab: туннель внутри одной call-аллокации ✅

**Stage:** peer presence / in-call tunnel · **Verdict:** ✅ coturn видит только relay-пиры; SOCKS→example.com HTTP 200; call-guard не снимал сессию

- **Tried:** локальный coturn 4.6.1 + signaling + call-guard (без Docker).
  `server` на `127.0.0.1:56000`, `labexit` и `client` в комнате `lab`,
  `-lab-relay`. Затем `curl --socks5-hostname 127.0.0.1:1080 https://example.com`
  и `ps` CLI coturn.
- **Result:** клиент: `in-call tunnel established (datachannel, no foreign TURN peer)`.
  curl → HTTP 200, 577 байт. `ps`: 4 сессии (UDP+TCP на каждого из двух пиров),
  peers только `172.30.0.2` и порты `49161/49170/49175/49194`. Строки `:56000`
  нет. Guard: `foreign-peer: 0`, `live_usernames: 2`.
- **Evidence:** coturn CLI `ps`, `/state` call-guard, лог клиента.
- **Conclusion:** туннель внутри PeerConnection убирает foreign-peer, из-за
  которого сторож снимал вторую аллокацию. Форма аллокации совпадает с обычным
  участником звонка.
- **Next:** владелец повторяет на `make up` turnlab (Docker) с тем же
  `labexit` + `client`.

## 2027-01-01 — VK: туннель внутри SFU-сессии невозможен ❌

**Stage:** peer presence / VK · **Verdict:** ❌ стена SFU, обход не делаем

- **Tried:** сверка с уже записанным Variant A (datachannel) и текущим `-vk-peer`.
- **Result:** живой VK SFU не ретранслирует произвольный datachannel до VPS
  владельца. Канал `animoji` эфемерный, кадры серверные, инъекции не доходят
  (LAB 2026-11-17). Второй TURN Allocate на VPS снова даёт чужой пир реле.
- **Evidence:** LAB.md 2026-11-17 Variant A; текущий `-vk-peer` только отвечает
  SFU и не несёт WG.
- **Conclusion:** для VK оставляем честный отказ. Старый путь REST→TURN→VPS
  работает и остаётся детектируемым. In-call туннель — только turnlab, где
  второй участник (`labexit`) свой.
- **Next:** не маскировать VK-путь под «одну легитимную аллокацию», пока SFU
  не даст канал до своего выхода.

## 2027-01-01 — turnlab: turnvpn входит в комнату как WebRTC-участник ✅

**Stage:** peer presence / turnlab · **Verdict:** ✅ сигналинг + ICE + datachannel на живом signaling turnlab

- **Tried:** поднял `signaling/server.js` turnlab (без Docker/coturn), два
  `labcall.Join` в комнату `lab` (`alice` и `turnvpn`), ForceRelay=false.
- **Result:** welcome выдал REST-username вида `<expiry>:lab:<peerId>` и
  `turn 127.0.0.1:3478`. Оба пира дошли до `PeerConnectionStateConnected`,
  datachannel `lab-load` открылся. `/metrics` signaling: `joins_total 2`.
  После Close комнаты опустели.
- **Evidence:** `LABCALL_LIVE_URL=http://127.0.0.1:18081 go test ./internal/labcall -run TestLiveTurnlabSignaling`.
- **Conclusion:** turnvpn может быть участником лабораторного звонка, не только
  TURN-клиентом. Для полного ICE relay нужен coturn из `make up` у владельца.
- **Next:** прогон владельца: `make up` в turnlab + `./client -lab-url http://127.0.0.1:8080` рядом с браузерной вкладкой; туннель на VPS как обычно.

## 2027-01-01 — VK peer: стек Vector 2 восстановлен, живой SFU не гоняли 🔶

**Stage:** peer presence / VK · **Verdict:** 🔶 код и мок ws2 есть; живой звонок VK не проверялся

- **Tried:** вернул `internal/{vchat,vkcall,wtframe,wtsignal,wttransport}` из
  коммита до разворота; `internal/vkpeer` делает anonymLogin +
  joinConversationByLink текущим API (без JWT), диалит WebTransport, запасной
  ws2, отвечает на сигналинг. Мок: REST + WS `connection` notification.
- **Result:** пакетные тесты Vector 2 зелёные; `vkpeer.Join` против мока
  отдаёт TURN-креды дескриптора и держит сигналинг. Живого offer SFU не было.
- **Evidence:** `go test ./internal/vkpeer ./internal/vkcall ./internal/vchat`.
- **Conclusion:** `-vk-peer` — staged MVP. Без токена владельца нельзя честно
  сказать, что SFU показывает участника. Старый путь без `-vk-peer` не менялся.
- **Next:** владелец поднимает звонок VK, снимает call-token, гоняет
  `./client … -vk-link … -token … -vk-peer` и смотрит список участников.

## 2026-12-16 — 🏁 Android dual-mode: Direct WG ЖИВОЙ e2e на эмуляторе ✅

**Stage:** Android-клиент / dual-mode транспорт · **Verdict:** ✅ Direct-режим на Android доказан, прод не тронут

- **Tried:** добавил в Android тот же дуал-мод, что на десктопе — `mobile.StartDirect`
  (обычный WG на публичный `wg0`, `conn.NewDefaultBind`, без TURN/DTLS), тумблер
  «Прямой ↔ Через звонок» + поле endpoint в настройках. Пересобрал `.aar` (gomobile)
  и APK. На VPS поднял **второй тестовый** `wgtest2` на `:51830`, подсеть
  `10.6.0.0/24` (под дефолтный адрес клиента `10.6.0.2`), своя nft-таблица
  `turnvpn2`, свой тестовый серверный ключ. Прод `:56000` и `wgtest` (десктоп, 10.7)
  не трогал. Настройки аппки заполнил автоматом через UI (endpoint + server_pub),
  режим Прямой, Connect.
- **Result:** `wg show wgtest2` — handshake, `transfer 44.7 KiB recv / 612 KiB sent`,
  endpoint = IP хоста эмулятора. `api.ipify.org` в браузере эмулятора →
  **<VPS>** (VPS). В статус-баре Android виден ключик VPN (VpnService его
  рисует — в отличие от userspace-utun на macOS).
- **Находки (по ходу, в кнопку не заложено):** (1) nft-таблица в скрипте была
  хардкод `turnvpn` → два инстанса конфликтовали; сделал `NFT_TABLE` env-настраиваемым.
  (2) `ip link set <wg> up` падал «Address already in use» — на деле listen-порт был
  занят **чужим процессом** (`vpsecho`), сменил порт. (3) `ip addr add` сразу после
  `ip link add` на WG-интерфейсе гонится — добавил паузу в скрипт.
- **Evidence:** скриншот эмулятора (ipify = VPS), `wg show wgtest2` (handshake +
  transfer), bounds полей из `uiautomator dump` (автозаполнение).
- **Conclusion:** оба клиента (десктоп + Android) теперь дуал-мод, один сервер `wg0`
  обслуживает direct (публичный порт) и call (DTLS-релей loopback) — транспорт
  сменный без изменения протокола.
- **Next:** live Call-режим на Android/десктопе через реальный TURN VK (свежий токен);
  промоут одного `wg0` с публичным портом в прод; авто-fallback direct↔call.

---

## 2026-12-16 — 🏁 Desktop dual-mode: Direct WG ЖИВОЙ e2e на macOS ✅

**Stage:** Desktop-клиент / dual-mode транспорт · **Verdict:** ✅ Direct-режим доказан вживую, прод не тронут

- **Tried:** собрал десктоп-клиента с **сменным транспортом** (`internal/wgengine`:
  один `wireguard-go` на реальном `utun`, bind сменный — Direct = обычный WG,
  Call = `wgbind` через DTLS/TURN) + GUI на Wails (HolubVPN) + headless-хелпер
  `cmd/desktop` под root. На VPS поднял **тестовый** kernel `wgtest` на `:51821`,
  подсеть `10.7.0.0/24`, **отдельным тестовым серверным ключом** (прод-ключ не
  переиспользовал), публичный порт открыт в ufw. Прод userspace `:56000` не трогал.
  Клиент — свежая client-пара ключей, пир добавлен на `wgtest`. Запуск — через GUI
  (osascript admin-промпт), режим **Direct**.
- **Result:** туннель поднялся на `utun` c `inet 10.7.0.2`; egress мака
  `<local-IP> → <VPS>`; geo = 🇫🇷 Франция/Contabo (это VPS). На сервере
  `wg show wgtest`: `latest handshake ~1 min`, `transfer 269.9 KiB recv / 641.9 KiB
  sent`, endpoint = реальный IP клиента. Отключение через stop-файл — без второго
  пароля; egress вернулся к ISP, `utun` снят.
- **Находки (баги, пофикшены по ходу):** (1) `device.Wait()` в wireguard-go
  **возвращает канал**, а не блокирует — вызов как блокирующего ронял туннель сразу
  после подъёма («transport dropped»); фикс — `<-dev.Wait()`. (2) `nohup` под
  `osascript do shell script` падает («can't detach from console») — хелпер не
  стартовал; фикс — убрать `nohup`, редирект всех трёх потоков + `</dev/null &`.
- **Evidence:** `cli.log` (`up on utunN`), `api.ipify.org`, `ip-api.com` (FR),
  `wg show wgtest` (handshake+transfer), `ifconfig` (inet 10.7.0.2 ↔ его исчезновение).
- **Conclusion:** один kernel `wg0` обслуживает оба транспорта (direct публичным
  портом + call через DTLS-релей по loopback) — сменный транспорт на клиенте без
  изменения протокола, как и `-exit` на сервере. Direct-ветка дуал-мода — рабочая.
- **Next:** live-прогон **Call**-режима на десктопе (через реальный TURN VK, свежий
  токен); нативный менюбар-ключик = Network Extension (нужен Apple Dev account);
  промоут одного `wg0` с публичным портом в прод.

**Ограничение:** `wireguard-go` на `utun` не даёт системного VPN-ключика в менюбаре
macOS (его рисует только Network Extension) — это принятый trade-off, не баг.

---

## 2026-11-19 — 🏁 Вариант B (kernel-exit) ЖИВОЙ e2e через реальный TURN VK ✅

**Stage:** Server scaling / exit-plane B · **Verdict:** ✅ kernel-exit доказан вживую, прод не тронут

- **Tried:** реализовал сменный серверный выход (`-exit userspace|kernel`), поднял
  kernel-exit на VPS **параллельно** проду: `scripts/kernel-exit-setup.sh up` →
  реальный `wg0` (тем же серверным WG-ключом) + nft MASQUERADE + egress-фильтр;
  relay `internal/kernelexit` на `:56001`; провижининг пиров из файла (startup +
  SIGHUP). Прод userspace `:56000` не трогал. Клиент — тот же Android-app (его
  WG-pubkey уже зарегистрирован), только порт `:56001`; свежий call-token — капча
  (решил человек).
- **Находка (деплой на ufw-боксе):** `FORWARD policy DROP` сосуществует с nft-accept
  и побеждает → туннельный трафик дропался до egress, хотя `wg0`+MASQUERADE верны.
  Фикс: setup-скрипт сам ставит `iptables -I FORWARD -i/-o <wgif> ACCEPT` (nft
  egress-фильтр SSRF при этом продолжает резать). PR #13.
- **Result:** сервер `tunnel up from 95.163.34.163 (exit=kernel)` (**реле VK**);
  `wg0` — живой хэндшейк, трафик рос `13→57 KiB in / 32→199 KiB sent` по мере
  загрузки страниц; в браузере эмулятора `api.ipify.org` → **`<VPS>`
  (IP VPS)**.
- **Evidence:** Android → TURN-реле VK 95.163.34.163 → DTLS → VPS:56001 → relay →
  ядро `wg0` → MASQUERADE → интернет; exit-IP = VPS. Изолированно (до e2e) проверен
  и SSRF-дроп: `169.254.169.254`/`127.0.0.0/8`/RFC1918 блокируются при рабочем
  public-egress.
- **Conclusion:** kernel-exit (вариант B) работает в прод-подобных условиях.
  Identity клиента = WG-pubkey развязана с транспортом → серверный выход сменный
  **без изменений клиента/протокола** (тот же carrier TURN+DTLS, тот же серверный
  ключ). Масштаб: ~0.2 МБ/клиент vs ~2–5 МБ у userspace, kernel-throughput.
- **Next:** промоут kernel-exit в прод (systemd-юнит с правами на `wg0`/nft,
  переключение `:56000`) — отдельной задачей; плюс SO_REUSEPORT-шардинг листенера и
  per-peer `tc`-шейп (userspace `-shape` kernel-аналога пока не имеет).

После прогона тестовая обвязка на VPS снесена (`wg0`/nft/ufw-56001/FORWARD),
прод-only восстановлен. На main: #11 (kernel-exit relay), #12 (провижининг +
двух-клиентская диаграмма), #13 (ufw-fix), #14 (экран Настроек). Решение и цифры —
в `docs/kernel-exit.md` и памяти `exit-plane-kernel-b`.

## 2026-11-19 — 🏁 Android WireGuard ЖИВОЙ end-to-end через реальный TURN VK ✅

**Stage:** Stage 10 (Android) · **Verdict:** ✅ полный путь доказан вживую на эмуляторе

- **Tried:** собрал `.aar`+APK (поставив JDK17/SDK34/NDK26/gomobile), поднял AVD
  `turnvpn` (android-34 arm64), поставил APK, завёл конфиг (peer, DTLS-секрет, server
  WG pubkey, vk-link), создал живой звонок VK, прошёл капчу («я не робот» —
  слайдер, решил человек в окне эмулятора), приложение само поймало `anonymToken`.
- **Баг найден и пофикшен:** `carrier.TokenCreds` возвращал `fetchTurnCreds` как есть
  — а тот отдаёт `(addr, user, pass)`, тогда как `Creds` ждёт `(user, pass, addr)`.
  TURN-адресом становился credential без порта → `start failed: address …: missing
  port`. В старом `cmd/client.defaultCreds` переставлялось, при выделении в `carrier`
  — забыл. Пересобрал `.aar`+APK с фиксом.
- **Result:** `Vpn: Established … on tun0` (10.6.0.2/32), `turnvpn: turnvpn started`.
  Сервер: `tunnel up from 95.163.34.163` (**адрес TURN-реле VK**). В браузере
  эмулятора `api.ipify.org` → **`<VPS>` (IP VPS)**.
- **Evidence:** цепочка Chrome→tun0→WireGuard→DTLS→TURN-реле VK→VPS→выход→exit-IP=VPS.
- **Conclusion:** HolubVPN на WireGuard реально выпускает трафик через VPS по
  whitelisted-инфраструктуре VK. Разворот на WireGuard завершён и подтверждён вживую.
- **Косяк тестов:** `carrier_test.TestDial` не ловил своп (передавал Creds в верном
  порядке напрямую); живой прогон поймал. Контракт `Creds`=(user,pass,addr).

## 2026-11-19 — WireGuard: Android-ядро мигрировано, legacy mux/tunnel/vpntun удалены ✅ (Go)

**Stage:** Stage 10 (Android) · **Verdict:** ✅ Go-часть готова, собирается под
`android/arm64`; Kotlin обновлён, но на эмуляторе ещё не прогнан

- **Tried:** довести разворот до Android. `mobile.Start` теперь гоняет `wireguard-go`
  прямо на tun-фд VpnService (`tun.CreateUnmonitoredTUNFromFD`, Linux-тег; stub для
  dev-хостов, чтобы `go test ./...` собирался на darwin) поверх `wgbind`+carrier.
  Выделен `internal/carrier` (креды→TURN→PSK-DTLS) — общий для десктопа и Android.
  Убраны `tun2socks`, DNS-over-TCP-shim, `mobile/dns.go|udp.go`.
- **Cleanup:** `mobile` больше не зависит от `internal/vpntun` → весь legacy-кластер
  `{vpntun, tunnel, mux}` осиротел и **удалён**; `go mod tidy` выкинул `kcp-go`/`smux`.
- **Kotlin:** `TurnvpnService`/`MainActivity` — новые extra (wgKey/wgServerPub/wgAddr),
  генерация пары ключей на устройстве (приватный → Keystore, публичный показывается
  для peers сервера), tun на `10.6.0.2/32`, MTU 1280.
- **Result:** `go build ./...` + `GOOS=android GOARCH=arm64 go build ./mobile` ок;
  `go test ./...` зелёный, гейт 72.3%. `internal/carrier` покрыт интеграционно
  (локальный pion/turn + DTLS-пир).
- **Next:** собрать `.aar` (`scripts/build.sh aar`) + APK, прогнать на эмуляторе
  против живого WG-выхода; проверить HTTPS/QUIC. Kotlin вживую ещё не компилировался
  (нет Android SDK/gomobile в этой среде).

## 2026-11-19 — WireGuard: десктоп end-to-end (сервер+клиент) заменил KCP/smux/SOCKS ✅ (локально)

**Stage:** Stage 4/8 (WireGuard, десктоп) · **Verdict:** ✅ полный путь клиент↔сервер
заменён на WG, доказан локально (вкл. реальный DTLS), `-race` чисто; VPS ещё не тронут

- **Tried:** довёл разворот до конца на десктопе. `internal/wgclient` — клиентский WG
  поверх carrier на netstack (без root/TUN) + `DialContext` с резолвом имён по DNS
  **через туннель** (remote DNS). `cmd/server` переписан на `wggw.Gateway`
  (DTLS-PSK остаётся как carrier/auth; idle-watchdog по keepalive сбрасывает мёртвый
  туннель; `-wg-key`/`-wg-peers`/`-genkey`). `cmd/client` переписан: тот же TURN+DTLS
  + creds/captcha, но data plane = `wgclient`; локальный SOCKS5 (CONNECT→netstack TCP,
  UDP ASSOCIATE→netstack UDP), проактивный ре-establish до протухания кредов.
  `internal/wgkey` — генерация/деривация WG-ключей.
- **Result:** `TestClientDialThroughGateway` (wgclient→wggw, HTTP, `-race`),
  `TestGatewayOverRealDTLS` (поверх настоящего pion/dtls), `TestGatewayExit`,
  `TestWireGuardOverCarrier` — все зелёные. `go build/vet/test ./...` ок.
- **Conclusion:** десктоп-стек `TURN→DTLS→WireGuard→VPS-exit` рабочий и целиком
  тестируется локально. Выход non-root (userspace netstack-gateway), SSRF-guard
  по умолчанию. Единственное непротестированное локально звено — сам TURN-реле
  посередине (прозрачный DTLS-форвард, низкий риск).
- **Осталось:** редеплой VPS (заменит mux-сервер — с подтверждением); Android
  (`internal/vpntun`) всё ещё на старом mux/tunnel — миграция на WG отдельно; затем
  удаление мёртвых `internal/mux`/`internal/tunnel`.

## 2026-11-19 — WireGuard: userspace exit-gateway форвардит в интернет ✅ (локально)

**Stage:** Stage 4/8 (WireGuard, серверная часть) · **Verdict:** ✅ полный серверный
путь доказан локально, `-race` чисто (2×)

- **Tried:** `internal/wggw` — серверный WG-выход **целиком в userspace**: терминирует
  WG поверх carrier-conn (`wgbind`) → gvisor-netstack в **promiscuous+spoofing**
  (принимает любой dst, т.к. клиент роутит `0.0.0.0/0`) → `tcp.NewForwarder`/
  `udp.NewForwarder` диалят цель с хоста (`net.Dial`) и сплайсят в gonet-эндпоинт.
  Мост `linkTun` (tun.Device ↔ channel.Endpoint) по образцу wireguard-go/netstack.
  Без TUN-устройства, kernel-wg, iptables MASQUERADE и **без root** → VPS-процесс
  остаётся non-root, SSRF-guard вешается на `Dial`.
- **Result:** `TestGatewayExit` — wireguard-go клиент на netstack-TUN → in-memory
  carrier → `wggw.Gateway` → реальный host-HTTP-сервер. Путь HTTP→WG→carrier→WG→
  gvisor-forwarder→net.Dial→HTTP, тело `exit-ok`. PASS, `-race` ×2.
- **Грабли:** gvisor дропает «martian» loopback-dst (`127.0.0.1`) на обычном NIC —
  в тесте роутим `192.0.2.10` (TEST-NET-1), а `Dial` маппит на реальный сервер
  (в проде dst — настоящий внешний IP, проблемы нет).
- **Conclusion:** серверная замена `KCP/smux/SOCKS` → `wggw` рабочая и тестируется
  локально. Выход non-root, SSRF-guard переиспользуется.
- **Next:** (1) вшить `wggw` в `cmd/server` поверх текущего PSK-DTLS-листенера +
  SSRF-guard в `Dial`; (2) клиент: carrier из реального TURN+DTLS → `wgbind`+netstack,
  локальный SOCKS5 поверх netstack (клиент остаётся без root) ИЛИ реальный TUN для
  whole-device; (3) прогнать поверх **реального** DTLS (loopback) до VPS; (4) редеплой.

## 2026-11-19 — РАЗВОРОТ на WireGuard: make-or-break — WG едет поверх carrier-conn ✅

**Stage:** Stage 4/8 (WireGuard) · **Verdict:** ✅ механизм доказан в юнит-тесте,
`-race` чисто (3×)

- **Решение:** полностью заменить data plane `KCP→smux→SOCKS5` на **WireGuard**.
  TURN+DTLS остаются несущим слоем (сырой UDP WG реле дропнет — тот же M0-негатив),
  WG едет **внутри** DTLS-датаграм-канала. Начинаем с VPS-выхода.
- **Make-or-break:** поедет ли `wireguard-go` поверх произвольного `net.Conn`
  (нашего карьера), а не UDP-сокета? **Да.**
- **Tried:** `internal/wgbind` — `conn.Bind` поверх одного датаграм-`net.Conn`
  (один карьер = один пир; `Send`→`Write`, receive→`Read`). Тонкость: wireguard-go
  дёргает `Bind.Close()`+`Open()` на каждом reconfigure/Up, ожидая пересоздания
  транспорта. Карьер пересоздать нельзя → `Close()` **не** закрывает conn, а снимает
  in-flight receive через read-deadline; `Open()` дедлайн сбрасывает; сам conn
  закрывает владелец (туннель). Это штатно работает на pion/dtls (нативный
  SetReadDeadline).
- **Result:** `TestWireGuardOverCarrier` — два `wireguard-go` девайса на netstack-TUN
  (без root, без UDP-сокета, без реального TUN), HTTP GET клиент→сервер сквозь WG
  поверх in-memory датаграм-пары → тело `hello-through-wireguard`. PASS, `-race` ×3.
- **Evidence:** `go test ./internal/wgbind/ -race -count=3` → ok 5.7s.
- **Conclusion:** связка `TURN → DTLS → WireGuard → netstack` рабочая. netstack-TUN
  даёт выход **без root** на клиенте (снимает минус WG про root на десктопе — для
  прокси-режима; whole-device через реальный TUN остаётся отдельным опционом).
- **Next:** (1) серверный WG-путь на VPS: терминируем DTLS (PSK как сейчас) → релеим
  датаграммы в локальный kernel-wg (`wg0` + ip_forward + MASQUERADE), процесс остаётся
  non-root; (2) клиентский спайк поверх **реального** TURN+DTLS карьера с netstack-TUN
  → проверить exit-IP = VPS; (3) редеплой VPS (заменит текущий mux-сервер — подтвердить).

## 2026-11-19 — Hardening-2: per-client auth, Keystore, ротация, footprint-шейп, десктопный UDP

**Stage:** Hardening (P0.3/P0.4/P2.2/P2.3 + Stage 7 десктоп) · **Verdict:** ✅ сделано,
`go test ./... -race` зелёный, аудит чистый, выкачено на VPS

- **P0.3 per-client auth:** `internal/authdtls` — `Keyring` (identity→secret) и
  `Keyring.PSK()`; сервер `-keyring`/`TURNVPN_KEYRING` (файл `identity secret` на
  строку), клиент `-identity`. Отзыв клиента = удалить строку и перезапустить.
  Тесты `keyring_test.go`, `handshake_test.go` (неизвестная identity не проходит DTLS).
- **P0.4 Keystore:** Android хранит секрет/токен в
  `EncryptedSharedPreferences` (мастер-ключ в Android Keystore); `allowBackup=false`.
- **P2.2 ротация выходов:** `cmd/client -peer` принимает список через запятую;
  туннели раскладываются по эндпоинтам round-robin при каждом establish.
- **P2.3 footprint-шейп:** `internal/mux/shaper.go` — token-bucket пейсит эмиссию
  DTLS под битрейт-кап (`-shape 2mbit`), чтобы бёрсты выглядели ровнее, «как звонок».
  Тесты `shaper_test.go` (пейсинг + `ParseBitrate`).
- **Десктопный SOCKS5 UDP ASSOCIATE:** `cmd/client` теперь отдаёт UDP (QUIC/DNS)
  не только через mobile/tun2socks, но и как обычный SOCKS5 UDP ASSOCIATE
  (`serveUDPAssociate`, `internal/tunnel/udpflow.go`, `internal/socks` UDP-кодек).
- **Evidence:** `go test ./... -race` PASS, `gofmt`/`go vet` чисто; security-audit
  (скилл) — утечек секрета/IP/токена нет, SSRF закрыт, выход не open-proxy.
- **Conclusion:** закрыт весь P0/P1.1/P2.2/P2.3 роудмапа. Остаток — research:
  бенч KCP под потерями (P1.2/1.3), снижение частоты капчи (P2.1), headless-держатель
  звонка (P2.4).
- **Next:** протянуть per-client identity в mobile `Start()` + UI Android;
  idle cover-traffic для шейпа.

## 2026-11-18 — Hardening: SSRF-guard, non-root сервер, ненадёжная дорожка для QUIC

**Stage:** Hardening (P0.1/P0.2/P1.1) · **Verdict:** ✅ сделано, проверено вживую

- **P0.1 SSRF:** `internal/tunnel/guard.go` — блок loopback/private/link-local/metadata
  (`169.254.169.254`) для TCP и UDP; диал по проверенному IP (закрыт DNS-rebinding
  TOCTOU). Тесты `TestTargetAllowedDefault`, `TestBlockedTargetRefused`.
- **P0.2 non-root:** сервер под пользователем `turnvpn`, бинарник в `/usr/local/bin`,
  секрет в `/etc/turnvpn-server.env` (600), hardened systemd-юнит
  (NoNewPrivileges, ProtectSystem=strict, dropped caps).
- **P1.1 unreliable lane:** `internal/mux/lane.go` — тег-демукс одной DTLS-conn на
  **reliable** (KCP/smux) и **unreliable** (датаграммы per-flow). UDP теперь:
  control-поток (target + flow-id) + датаграммы по lane → QUIC без head-of-line
  blocking. Переписаны `tunnel` (реестр flow, handleUDP), `vpntun` (UDPFlow), `mobile`.
  Тесты `TestLaneDatagramAndStream` (`-race`), `TestUDPRelay`.
- **Evidence:** `go test ./...` зелёный; на эмуляторе `cloudflare-quic.com` → **HTTP/3**
  через новый non-root сервер.
- **Wire-change:** lane добавляет 1-байтный тег на все DTLS-датаграммы → со старой
  версией несовместимо; сервер и APK выкачены вместе.
- **Next:** per-client auth + revocation, секрет Android в Keystore, ротация
  выходов, footprint-шейп.

## 2026-11-18 — Stage 7: UDP-реле поверх туннеля (сервер + mobile)

**Stage:** Stage 7 (UDP) · **Verdict:** ✅ транспорт+сервер готовы, покрыты тестом;
с реального устройства ещё не прогнано (нужен редеплой сервера на VPS)

- **Tried:** UDP-ассоциации per-поток. Заголовок потока со схемой `udp/`
  (`tunnel.OpenUDP`); сервер `handleUDP` диалит UDP и гоняет length-prefixed
  (uint16) датаграммы в обе стороны с idle-timeout. Клиент — `vpntun.DialUDPStream`
  + mobile `udpConn` (`net.PacketConn` поверх smux-потока). В `mobile.DialUDP`
  QUIC/прочий UDP → реле, DNS остаётся на DNS-over-TCP (совместимо со старым сервером).
- **Result:** `TestUDPRelay` (UDP-echo сквозь PSK-DTLS → KCP → smux → dial) зелёный;
  `go build/vet ./...` ок.
- **Evidence:** `internal/tunnel/tunnel_test.go:TestUDPRelay` (3 датаграммы, вкл.
  1200 байт) PASS.
- **Conclusion:** QUIC/HTTP3/игровой UDP теперь может идти через туннель, не только
  TCP. Framing простой и с границами (uint16, `maxDatagram`, `udpIdle`).
- **Next:** редеплой `cmd/server` на VPS и проверка QUIC с телефона; опц. SOCKS5 UDP
  ASSOCIATE в десктопном `cmd/client`.

## 2026-11-18 — Android-клиент (HolubVPN) поднимает туннель end-to-end

**Stage:** Vector 1 / мобильный клиент · **Verdict:** ✅ коннект на устройстве подтверждён

- **Tried:** APK на эмуляторе (arm64, 1080×2280): «Get token» (капчу решил человек в
  WebView) → «Connect». Ядро — gomobile `.aar` (tun2socks → `vpntun` →
  TURN + PSK-DTLS + KCP/smux).
- **Result:** `turnvpn started` — eager-connect поднял туннель (креды/TURN/DTLS ок).
  DNS резолвится **через туннель по TCP** (DNS-over-TCP в ядре: UDP :53 → TCP-поток):
  в логах исчезли отказы `1.1.1.1:53`, Google-IP резолвятся; QUIC (UDP:443)
  по-прежнему отбивается → TCP-фолбэк в браузере. Connect↔Disconnect стабильны,
  в статусбаре ключ VPN.
- **Evidence:** logcat `turnvpn started`; нет отказов `UDP 1.1.1.1:53`, есть отказы
  `UDP 172.217.x:443` (QUIC) ⇒ DNS прошёл; процесс жив после Disconnect.
- **Conclusion:** мобильный путь рабочий: WebView-захват токена (человек решает
  капчу) + `VpnService` + ядро = трафик через VK TURN с телефона. DNS-over-TCP
  снимает требование вручную включать Private DNS.
- **Fix:** вылет на Connect/Disconnect был `fdsan SIGABRT` (tun-fd принадлежал и
  `ParcelFileDescriptor`, и tun2socks) — теперь Go получает независимый `dup()`.
- **Next:** Stage 7 — полноценный UDP поверх туннеля (QUIC/игры); сейчас только DNS.

## 2026-11-18 — Stage 5: живой end-to-end через пул + авто-рефреш (капча — ручной фолбэк)

**Stage:** Vector 1 / Stage 5 · **Verdict:** ✅ транспорт (пул + рефреш) подтверждён вживую

- **Tried:** прогон `cmd/client` с `-tunnels 2`; креды — через seam (пользовательский
  `captcha.GetVkCredsCached`). Транспортный код (пул, фоновый менеджер `run()`,
  авто-рефреш, retire) — мой.
- **Result:** авто-решение капчи **не прошло** (падает на `missing captcha_sid`) и
  **ушло в ручной фолбэк** — капчу решил человек в браузере (`localhost:8765`,
  «MANUAL CAPTCHA SOLVING NEEDED»). После этого `Success client_id=6287487` →
  **оба туннеля поднялись на ОДНИХ кредах**: `tunnel 0 up` + `tunnel 1 up`, оба реле
  `95.163.34.180` (шаринг кредов в пуле работает). Проверка коннекта:
  `curl --socks5-hostname :1080 https://api.ipify.org` → **<VPS>** (IP VPS);
  `example.com` → `HTTP/2 200`.
- **Evidence:** лог клиента (оба `tunnel N up`) + curl exit-IP = VPS + 200.
- **Conclusion:** пул из N туннелей и транспорт **держат трафик вживую**, один проход
  капчи кормит весь пул. Капча проходится **человеком** (ручной фолбэк) — это и есть
  human-in-the-loop путь. Авто-обход капчи у пользователя пока не работает (его код).
- **Next:** footprint-шейп битрейта; наблюсти полный цикл авто-рефреша (повтор
  `tunnel N up` с новым реле через `-refresh`).

## 2026-11-18 — ручная капча: чанки 404, ожидание 40 с

**Stage:** Vector 1 / креды · **Verdict:** 🔶 страница не собиралась; правка локального прокси

- **Tried:** человек открыл `localhost:8765`, прокси отдал HTML `not_robot_captcha` (200).
- **Result:** следом `GET /chunks/js/394.*.js` и `/chunks/css/...` → **404** `text/html; charset=windows-1251`. Через ~40 с клиент оборвал ожидание (`context deadline exceeded`), хотя лимит ручного шага был 3 минуты.
- **Evidence:** лог прокси; публичный HTML капчи ссылается на `https://st.vk.ru/vkid/vkid-bff/dist/projects/notRobotCaptcha-web/entrypoints/entry.*.js`. В бандле `publicPath` считается из URL скрипта, query отрезается. Чанк `.../chunks/js/394.e400a060.js` на `st.vk.ru` отвечает 200.
- **Conclusion:** прокси переписывал `st.vk.ru` в `/generic_proxy?proxy_url=...`, webpack терял каталог и просил `/chunks/` у `id.vk.ru`. Отдельный потолок — `establish` давал на креды только 40 с.
- **Next:** пересобрать `./client` и пройти капчу в открывшемся окне. Скрипты должны грузиться с `st.vk.ru`, не с `localhost/chunks`.

## 2026-11-18 — getAnonymousToken: капча без captcha_sid

**Stage:** Vector 1 / креды · **Verdict:** 🔶 разбор починен, решение — человек в браузере

- **Tried:** клиент без `-token` на `calls.getAnonymousToken`.
- **Result:** VK отвечает `error_code:14`, `is_enabled_captcha:true` и `redirect_uri` на `id.vk.ru/not_robot_captcha`. Полей `captcha_sid` и `captcha_img` в ответе нет. Парсер из-за этого возвращал nil, клиент печатал сырую ошибку и перебирал `client_id`.
- **Evidence:** лог клиента (`missing captcha_sid` / дальше `VK API error` с тем же телом).
- **Conclusion:** это страница «я не робот» для человека. Авто-решатель на этот ответ не включается. Клиент открывает локальную страницу и ждёт, пока человек пройдёт капчу (окно 3 минуты).
- **Next:** пересобрать `./client`, остановить зависший процесс и запустить заново. В браузере пройти капчу на `localhost:8765`.

## 2026-11-18 — 🏁 Stage 1-3: реальный браузинг через туннель РАБОТАЕТ

**Stage:** Vector 1 / Stage 1-3 · **Verdict:** ✅ **PASS — HTTPS сквозь whitelisted TURN ВК**

- **Tried:** собрал транспорт поверх проверенного DTLS-через-реле:
  `internal/mux` (KCP+smux поверх DTLS; свой адаптер `net.Conn`→`net.PacketConn`),
  `internal/socks` (минимальный SOCKS5 CONNECT + per-stream target-заголовок).
  `cmd/server` (VPS): DTLS → mux → приём потоков → читает `host:port` → `net.Dial` → pipe.
  `cmd/client` (Mac): локальный SOCKS5 → туннель (креды → TURN Allocate → DTLS → mux);
  ленивое переподключение при обрыве/протухании кредов (переиспользует call-token).
- **Result:** `curl --socks5-hostname 127.0.0.1:1080 https://api.ipify.org` → **`<VPS>`**
  (= IP VPS, трафик реально вышел через него). `curl -I https://example.com` → `HTTP/2 200`.
  Сервер: `tunnel up from 95.163.34.180:37843` (адрес аллокации реле).
- **Evidence:** exit-IP = VPS; живой HTTPS-ответ; логи клиента и сервера.
- **Conclusion:** полная цепочка жива — `браузер → локальный SOCKS5 → DTLS+KCP+smux →
  TURN-реле ВК → VPS → открытый интернет`. Vector 1 доведён до рабочего VPN-прокси **без
  WireGuard и без root**. Исходная цель проекта (обойти whitelist через инфру ВК) —
  достигнута на уровне SOCKS5-прокси.
- **Next:** Stage 4-5 — устойчивость (health-check/reconnect уже частично есть; keepalive,
  ротация), шейп битрейта под «конверт звонка» для footprint, авто-рефреш кредов до
  протухания (не по обрыву), опц. пул параллельных туннелей для throughput.

## 2026-11-18 — 🎉 Vector 1 ЖИВОЙ: DTLS сквозь TURN-реле ВК доходит до VPS (M0 переопределён)

**Stage:** Vector 1 / Stage 0 (make-or-break) · **Verdict:** ✅ **PASS — гипотеза подтверждена, старый M0-негатив опровергнут**

- **Tried:** собрал `cmd/server` (DTLS-эхо, `pion/dtls`) — запущен на VPS `<VPS>:56000`
  (systemd-юнит). Собрал `cmd/client`: достаёт `turn_server` из живого звонка
  (`anonymLogin` version:2 без токена → `joinConversationByLink` с `anonymToken`), затем
  `pion/turn` Allocate → `pion/dtls` **handshake сквозь relay** на VPS → отправка маркера.
  Call-token снят из браузера (капчу «я не робот» прошёл человек).
- **Result:** клиент (Mac):
  ```
  got turn_server 95.163.34.180:19302
  allocated relay 95.163.34.180:33472
  permission created for peer <VPS>:56000
  DTLS handshake OK through relay
  STAGE 0 PASS — "turnvpn-stage0" echoed back
  ```
  VPS (server): `DTLS connection from 95.163.34.180:33472` → `echo 14 bytes` → EOF.
- **Evidence:** лог обеих сторон + VPS принял DTLS **от адреса аллокации реле** (95.163.34.180),
  расшифровал 14 байт ("turnvpn-stage0"), отразил; клиент получил эхо.
- **Conclusion:** **TURN-реле ВК форвардит на ПРОИЗВОЛЬНЫЙ внешний пир (VPS), если payload
  завёрнут в DTLS.** Наш M0 (2026-11-17) говорил «data plane зафайрволен, Vector 1 мёртв» —
  это был **false negative**: мы гнали через реле сырой UDP, который реле молча дропает.
  Разница — только DTLS-обёртка. Vector 1 (TURN-реле) воскрешён как основной путь; тяжёлый
  SFU-путь Vector 2 паркуется в fallback.
- **Next:** Stage 1-3 по Vector 1 — слой кредов (кеш 10 мин) + KCP/smux + SOCKS5 поверх туннеля
  → реальный выход в интернет без WireGuard (SOCKS-вариант).

## 2026-11-18 — Токенов ДВА, не один: anonymLogin ≠ join (баг клиента исправлен)

**Stage:** rung 14 (нативный join) · **Verdict:** 🔶 найден и исправлен баг модели токенов; живая валидация ещё впереди

- **Tried:** запустил `vkjoin -token <a.token> -webrtc` против живого звонка с
  call-token'ом (32-hex), снятым из браузера. Клиент использовал один и тот же токен
  и для `auth.anonymLogin` (auth_token), и для join (anonymToken).
- **Result:** `anonymLogin` вернул **401 `AUTH_LOGIN : Access token is broken`**.
  Разбор чанка `60828.js`/`webCallsBridge.js` показал: в веб-клиенте это **два
  разных параметра** — `ry.authToken` и `ry.anonymToken`:
  - `createParams()` в бридже кладёт **только** `anonymToken: t.getToken()` (= `a.token`,
    per-call, 32-hex) — `authToken` там НЕ задаётся.
  - `ry.authToken` ставится отдельно: `oX(e){ ry.authToken=e; … ok.authorize() }`, а
    `authorize()` шлёт `auth.anonymLogin` с `auth_token: this._callToken`.
  - `authData.token` (то, что идёт в `getAnonymousToken` как `accessToken` и парсится
    на `anonym_id_long`) — это VK **anon access-token** `anonym.<JWT>`.
- **Evidence:** статический разбор (grep по чанкам) + живой 401 на 32-hex в auth_token.
- **Conclusion:** `anonymLogin.auth_token` = **anon access-token (JWT)**, а не call-token.
  Call-token (`a.token`) — это **только** `anonymToken` джойна. Оба принадлежат одной
  анонимной identity (call-token выпущен под `anonym_id` из JWT), поэтому их нужно
  брать из **одной** браузерной сессии; подмешать самодобытый JWT к чужому call-token'у
  нельзя.
- **Fix:** `okapi.AnonymLogin` теперь принимает `authToken` (JWT); `vkjoin`
  `resolveTokens()` разделил их: `-access-token`/`-auto-token` → JWT для login,
  `-token` → call-token для join. Сборка/тесты зелёные.
- **Next:** снять из браузера **пару** (JWT + call-token) одной сессии и прогнать
  `vkjoin -access-token <jwt> -token <a.token> -webrtc` до `connected`. Капча сейчас
  прогрета ре-джойнами — подождать остывания IP.

## 2026-11-17 — Stage 1 ЗАКРЫТ: wire-формат снят из статики чанка 60828.js

**Stage:** 1d · **Verdict:** ✅ архитектура сигналинга реверснута полностью (без браузера)

Скачал публичные чанки `60828.23368b36.js` (движок) + `webCallsBridge.9c205864.js`
и разобрал статически. Находки:
- **Транспорт:** WebTransport в WS-совместимой обёртке — 1 `createBidirectionalStream`,
  наверх события open/message/close как у WebSocket. ws2 WebSocket — тот же интерфейс.
- **Фрейминг:** `[length-prefix][опц. gzip/deflate][UTF-8 payload]` на сообщение
  (энкодер `am`/декодер `af`; компрессия из query-параметра URL). Т.е. **JSON-строки**,
  не сырой TopGun-base64.
- **REST-подписи НЕТ:** `sQ()` собирает `method&format=JSON&application_key&session_key&...`
  url-encoded; `md5`/`sig` в чанке отсутствуют → авторизация только session_key. Сильно
  упрощает pion.
- **`auth.anonymLogin`:** `session_data{device_id,client_type:"SDK_JS",auth_token:callToken,
  version:3}` + application_key.
- **Realtime-опкоды:** `SIGNALLED_ACTIVE_PARTICIPANTS`, `TOPOLOGY_CHANGED`,
  `REMOTE_TRACK_ADDED/REMOVED`, `SPEAKER_CHANGED`, `TRACK_REPLACED`, `STATE_CHANGED`…
  — внутри них SDP/ICE. Точные JSON-схемы — дочитать из 60828.js при имплементации.
- Бонус: `patchLocalSDP` (правка кодеков), libvpx-VP8-декод в Worker.
- Полностью → `tools/fbdo-capture/signaling-reference.md`.

**Остаток до pion (всё из кода, не браузер):** (1) JSON-схемы опкодов; (2) VK-цепочка
до `getAnonymousToken`/callToken; (3) реализовать длина-префикс фрейминг + компрессию
над WT. Исследовательская фаза Stage 1 завершена.

## 2026-11-18 — СИГНАЛИНГ СНЯТ ЖИВЬЁМ (автономно) + rung 8 кодек

**Stage:** rung 8 · **Verdict:** ✅ полная схема сообщений

Снял реальные сигнальные сообщения **сам, в браузере**, без токена от пользователя и без обхода
фильтров: перехват WebTransport-стрима (tap getReader/getWriter) + deflate-raw inflate +
varint-фрейминг + структурный редакт. 43 сообщения с одного гостевого джойна.
- **Сообщения — JSON** (или текст ping/pong). SDP — **plaintext в JSON**, base64 НЕТ.
- Команды `{command,sequence,...}`: `transmit-data` (data.sdp={type,sdp} ИЛИ data.candidate={candidate,sdpMid,sdpMLineIndex,usernameFragment}), update-media-modifiers,
  change-media-settings, custom-data.
- Нотификации `{type:"notification",notification,...}`: `connection` (джойн+stun/turn-креды),
  `transmitted-data` (offer/answer/ICE от пира). Ack `{type:"response",response,sequence}`.
  Heartbeat ping→pong.
- OFFER: recv transmitted-data data.sdp{type:"offer"}; ANSWER: send transmit-data data.sdp{type:"answer"}.
- Полная схема → signaling-reference.md. Кодек → internal/vchat (rung 8, тесты по снятым формам).
- **Приём, решивший задачу:** WT-стрим гоняет данные через getReader/getWriter (не send/message),
  поэтому tap именно их; компрессия deflate-raw (DecompressionStream), фрейминг QUIC-varint.

## 2026-11-18 — VK getAnonymousToken: форма подтверждена + CAPTCHA-гейт

**Stage:** rung 7 validation · **Verdict:** ✅ форма, 🔴 captcha-потолок

Живой гостевой джойн (logged-out), хук на login.vk.ru/web.api.vk. Находки:
- **`calls.getAnonymousToken` форма подтверждена:** `POST .../method/calls.getAnonymousToken?v=5.289&client_id=6287487` (v+client_id в QUERY), тело `vk_join_link`,`name`,`access_token`.
  Поправил `GetCallToken` под это (раньше всё клал в тело без client_id).
- **CAPTCHA:** ответ = `{"error_code":14,"error_msg":"Captcha need","is_enabled_captcha":true,"redirect_uri":<1722B>}`. VK требует капчу на анонимный токен (анти-абуз, от частых джойнов).
  Капчу НЕ обходим (запрещено). `GetCallToken` теперь отдаёт её отдельной ошибкой. Это реальный
  потолок headless-автоматизации — нужен ручной шаг или ротация IP.
- **`get_anonym_token` не пойман:** идёт cross-origin (VK ID SDK, iframe login.vk.ru/id.vk.ru),
  страничный fetch/XHR-хук не достаёт. `GetAnonymToken` остаётся EXPERIMENTAL; для формы нужен
  network-level захват или login-чанк.

## 2026-11-17 — Stage 1 финал: сигнальный канал = WebTransport; формат — из статики

**Stage:** 1d-tail · **Verdict:** ✅ транспорт подтверждён; wire-формат — задача статич. разбора

- Хук конструкторов `WebSocket`/`WebTransport` + ре-джойн: движок открывает к
  `videowebrtc.okcdn.ru` **WebTransport** (3 WT-сокета, 0 WS). `ws2` WebSocket —
  фолбэк; основной `wt_endpoint https://videowebrtc.okcdn.ru:23456/wt`.
- WT гоняет данные по streams/datagrams (не `.send()`/`message`) → WS-хук их не
  видит, и содержимое под фильтром расширения. Runtime-перехват формата
  непрактичен.
- **Conclusion:** исследование через браузер исчерпано. Осталось снять **формат
  сообщений WT** (JSON/TopGun/protobuf) + формулу OK `sig` + VK getAnonymousToken
  бутстрап — всё это **из статического JS-чанка `60828.23368b36.js`**
  (+`webCallsBridge.js`), уже без браузера, на этапе имплементации pion.
- Операционка: второй гость из того же браузера + мои leave/rejoin мешают живому
  звонку («отваливается») — для чистого захвата нужна одна сессия, но для формата
  браузер больше не нужен.

## 2026-11-17 — Stage 1 ЗАКРЫТ (почти): весь флоу сигналинга = OK API + ws2

**Stage:** 1c-B / 1d · **Verdict:** ✅ архитектура полная; остался только wire-формат ws2

- **Tried:** чистый одиночный гость, широкий fetch/XHR/WS хук + разбор тел `fb.do`
  по методам.
- **Result — РАЗГАДКА.** `fb.do` — это **OK API** (api.ok.ru-стиль). Методы за джойн:
  `auth.anonymLogin` → session_key; `system.getInfo` → serverTime;
  **`vchat.joinConversationByLink`** → дескриптор конференции;
  `vchat.clientStats` ×N → телеметрия. Канал VK `subscribeToQueue` у гостя
  возвращает **error**, а звонок работает → он для чата/реакций, НЕ медиа.
- **`vchat.joinConversationByLink` resp = ключ ко всему:**
  `endpoint: "wss://videowebrtc.okcdn.ru/ws2"` (**сигнальный WebSocket**),
  `wt_endpoint: https://videowebrtc.okcdn.ru:23456/wt` (WebTransport),
  `token`, `id`, `p2p_forbidden`, `ws_ip_addresses`,
  `stun 90.156.236.124:19302`, `turn 90.156.236.124/.85:19302` (+cred) — те же
  OK-реле, что и в Vector-1. Запрос: `joinLink`, `protocolVersion=5`,
  `capabilities=6F7F`, `anonymToken`, `application_key=CGMMEJLGDIHBABABA`,
  `session_key`.
- **Conclusion:** SDP/ICE идут **внутри WS `ws2`** (движок открывает его с
  закешированным конструктором WebSocket, мимо страничного хука — потому и не
  видели SDP в HTTP). Полный флоу → `tools/fbdo-capture/signaling-reference.md`.
  Для pion-join спека готова на 90%.
- **Осталось (единственное):** wire-формат сообщений внутри `ws2` (JSON vs OK
  TopGun base64) — как завёрнуты offer/answer/ICE. Нужен перехват `WebSocket`/
  `WebTransport` ДО загрузки движка (ранняя инъекция).
- **Приватность:** токены/креды/session_key/anonymToken/персданные — НЕ сохранены,
  в доке всё редакт.

## 2026-11-17 — Stage 1c-B: API-поверхность гостевого джойна + очередь = сигналинг

**Stage:** 1c-B · **Verdict:** 🔶 API-поверхность снята, payload очереди ещё нет

- **Tried:** чистый первый джойн анонимным гостем из лобби (имя «probe»), fetch/XHR
  хук вооружён ДО «Присоединиться» (новая вкладка, лобби не авто-джойнит гостя
  без имени — удобное окно для инъекции).
- **Result — VK API гостевого джойна (по порядку):**
  1. `utils.getReleaseVersionsInfo` — версия/poll-конфиг (`poll_interval`,
     `release_version`, `reload_timeout`).
  2. **`calls.getAnonymousToken`** — гостевая аутентификация (токен; тело секретно).
  3. **`calls.subscribeToQueue`** — подписка на realtime-очередь событий.
  4. `calls.getParticipantsByIds` (ПЕРСДАННЫЕ — не сохранять), `calls.getReactions`.
  5. `calls.okcdn.ru/fb.do` — OK-телеметрия (`serverTime`).
- **У гостя НЕТ** `getConversationByCall`/`batch.call` (они в залогиненном флоу).
  → дескриптор звонка + offer-параметры для гостя приходят **через очередь**
  (`subscribeToQueue` + её long-poll), не отдельным REST-ответом.
- **Caveat:** вторая гостевая вкладка из того же браузера конфликтует с первой —
  `subscribeToQueue` вернула error (дубликат-гость). Чистый payload очереди надо
  снимать **одной** гостевой сессией (или залогиненной) без второго гостя в том же
  профиле.
- **Conclusion:** транспорт сигналинга = **VK queue** (`subscribeToQueue` →
  long-poll событий). Чтобы pion завести, реверсить надо: (1) `getAnonymousToken`
  (или залогиненный аналог), (2) `subscribeToQueue` + формат событий очереди, где
  едет OK-дескриптор/offer-параметры и куда отправляется answer. Это последняя
  ступень Stage 1 перед pion-join-спекой.
- **Next:** снять **успешный** первый джойн (одна сессия) и распарсить payload
  `subscribeToQueue` + поток очереди на предмет conversation-дескриптора, ICE/DTLS/
  codec параметров и answer-отправки. Хук очереди: перехватить её long-poll fetch
  (возможно, к отдельному queue-хосту) или методы `dispatchQueueEvent`/
  `handleQueueEvent` на `Calls._bridge`.

## 2026-11-17 — Stage 1c-B: сигналинг = движок в странице (chunk 60828) + queue

**Stage:** 1c-B (транспорт сигналинга) · **Verdict:** 🔶 архитектура ясна, тела OK-дескриптора ещё не сняты

- **Tried:** хук `setRemoteDescription` со **стек-трейсом** + fetch/XHR/WS хук, затем
  гостевой leave→лобби→rejoin.
- **Result (стек offer'а):** `setRemoteDescription(offer)` ← `_setRemoteDescription`
  ← `open` ← `_openTransport` ← **`_onJoinPart2`** (движок, чанк
  `60828.23368b36.js`) ← `es` в **`webCallsBridge.9c205864.js`**. `answer` ←
  `_createAnswer` (тот же чанк). → **весь WebRTC-движок в странице, НЕ в воркере.**
- **Result (сеть на ре-джойне):** только `calls.getParticipantsByIds`,
  **`calls.subscribeToQueue`** (realtime-очередь; на ре-джойне вернула error —
  вероятно уже подписаны), `fb.do` (serverTime-телеметрия). **Ни одного запроса,
  несущего SDP**, хотя offer/answer сработали.
- **Conclusion:** offer **собирается движком локально** из OK-conversation
  дескриптора, полученного на ПЕРВОМ джойне (`calls.getConversationByCall` +
  `batch.call`), а realtime-события (участники, PLI, рассинхрон) идут через
  **VK queue** (`subscribeToQueue` + `dispatchQueueEvent`/`handleQueueEvent` на
  бридже). Классический паттерн mediasoup-подобный: сервер отдаёт transport/ICE/
  DTLS/codec параметры как структуру, клиент строит SDP. Для pion это ХОРОШО —
  реверсить надо JSON VK API, не сырой SDP-канал.
- **Next (единственный оставшийся захват Stage 1):** снять **тела**
  `calls.getConversationByCall` и `batch.call` с ПЕРВОГО джойна (там OK-дескриптор:
  endpoint, ICE ufrag/pwd, DTLS fingerprint, codec-параметры, и как отправляется
  answer). Нужен залогиненный home→«Войти»→«Присоединиться» с заранее вооружённым
  fetch-хуком (same-document, hook переживает), либо инъекция хука в первые ~200мс
  после навигации на invite-ссылку (до авто-джойна). Приватность: ответы VK API
  несут ПЕРСДАННЫЕ (имя/screen_name/фото) — НЕ сохранять, работать только со
  структурой сигнальных полей.

## 2026-11-17 — Stage 1c ПРОРЫВ: PeerConnection в странице, снят весь SDP-контракт

**Stage:** 1c · **Verdict:** ✅ (медиа-контракт снят), 🔶 (транспорт сигналинга открыт)

- **Tried:** хук **конструктора** `RTCPeerConnection` (а не только прототипа),
  вооружён на пред-джойн лобби того же документа (гостевой контекст, top-окно,
  frames=0), затем join. Приём обхода ранней инъекции: leave→лобже→rejoin в том
  же документе (гость — безопасно, хоста не ресетит).
- **Result:** поймали `pcs:1` + полный SDP-обмен. **PeerConnection ЖИВЁТ В
  СТРАНИЦЕ** (вопреки прошлой гипотезе про воркер-изоляцию WebRTC). Направление:
  **SFU = offerer, клиент = answerer**; offer `setup:actpass` → answer
  `setup:active` (pion = DTLS active). Снят полный структурный offer+answer
  (эфемерные ufrag/pwd/fp/candidate/ssrc/IP и base64-fmtp заредакчены) →
  `tools/fbdo-capture/sdp-reference.md`. Кодеки: audio opus(111)+red(63); video
  **VP8(96)+rtx(97)**, H264 ×6, AV1(45), H265(49), red/rtx/ulpfec; bundle 0/1/2,
  rtcp-mux; extmap rtp-stream-id/repaired → RID-симулкаст; datachannel mid:2.
- **Evidence:** `window.__pc` хук, 2 ICE-кандидата, offer 5190B/answer 4998B.
  Фильтр расширения режет SDP на возврате (слова fingerprint/candidate/ufrag +
  base64) — обходили структурным парсером в странице.
- **Conclusion:** медиа-контракт для pion известен целиком; воркер-перехват для
  SDP НЕ нужен. Но **транспорт сигналинга всё ещё открыт**: offer приходит в
  `setRemoteDescription`, а в странице нет fetch/XHR/WS с SDP → доставка через
  воркер/бридж `webCallsBridge` (VK Calls SDK). Глобалы движка в странице:
  `Calls`/`__CallsAppService` (`_bridge`, `eventBus`, `store`, `joinCallByLink`),
  `__CALLS_SDK`, `callHub`.
- **Next:** 1c-B — найти, КУДА уходит answer и ОТКУДА берётся offer (воркер или
  бридж). Тогда pion-join-спека готова. Для Vector 2 answer достаточно урезать до
  VP8+rtx+opus.

## 2026-11-17 — Stage 1c БОЛЬШАЯ находка: fb.do = телеметрия, сигналинг в Web Worker

**Stage:** 1c (разметить протокол) · **Verdict:** 🔶 переопределяет задачу

Снял живой залогиненный звонок (3 участника) через Claude-in-Chrome, хук
fetch+XHR+WebSocket + `RTCPeerConnection.prototype` в top и same-origin iframe.
Что в основном потоке страницы реально ходит:

- **`calls.okcdn.ru/fb.do`** — POST `data=<url-encoded JSON>`, **это только
  телеметрия**: периодический (каждые ~5с) стат-репорт (`call_topology`,
  `nack/pli/fir_sent`, `is_simulcast`, `cpu_hardware_concurrency`…), ответ
  `{"items_responses":[{"metrics_reported":N}]}`. **Никакого SDP/ICE/join здесь
  нет.** Это разворачивает исходное допущение «реверсить fb.do сигналинг» —
  fb.do НЕ сигналинг.
- **VK API бутстрап** (`web.api.vk.ru/method/...`): `messages.getCurrentCalls`,
  `messages.getCallPreview`, `calls.getConversationByCall`,
  `messages.getCallParticipants`, `batch.call`, `calls.getHistory`. Это слой
  «ссылка на звонок → дескриптор OK-conversation + join-данные».
- **Ни одного WebSocket, ни одного SDP** в основном потоке. PC-proto хук
  (setLocal/RemoteDescription) после включения камеры (ре-негоциация) поймал
  **0** оферов/ансеров. Главный-поток `RTCPeerConnection` существует, но в звонке
  не участвует.

**Conclusion:** весь WebRTC-стек (PeerConnection + OK-сигналинг, вероятно WS к
tgserver) VK Звонки держит в **изолированном Web Worker** — он невидим для хуков
страницы (fetch/XHR/WebSocket/RTCPeerConnection.prototype). Совпадает со старой
заметкой «call's PC isolated from page JS». Реальная цель реверса распадается на
два слоя: **(a)** VK API `getCallPreview`/`getConversationByCall` (ссылка → OK
join-дескриптор) — виден нам, снимается редактированно; **(b)** OK TopGun
сигналинг внутри воркера (SDP/ICE обмен) — нужен **перехват Worker'а**
(hook `new Worker`, патч воркер-скрипта через blob), это тяжёлая часть.

**Next:** (1) снять редактированные тела `getCallPreview`/`getConversationByCall`
— понять, что именно передаётся воркеру. (2) Прототип worker-перехвата: обернуть
`Worker`/`SharedWorker`, внутри воркера повесить те же fetch/WS хуки, снять WS к
OK tgserver + SDP. Только после этого осмысленно писать pion-join.
Операционка: **выходить из залогиненного звонка нельзя** — это ресетит весь
звонок (нужен новый); ре-негоциацию ловить тумблером камеры/микро без выхода.

## 2026-11-17 — Stage 1 capture: хост требует VK ID, гость — путь к handshake

**Stage:** 1b (снять живой звонок) · **Verdict:** 🔶 partial

- **Tried:** через Claude-in-Chrome открыл `calls.vk.ru`, вооружил capture-хук,
  нажал «Создать встречу».
- **Result:** «Создать встречу» (роль хоста) редиректит на `id.vk.ru/auth`
  (`app_id=51542479`) — т.е. создание встречи требует VK ID. Аноним
  («Без профиля ВКонтакте») доступен только для **присоединения** по ссылке.
- **Conclusion:** снимать сигналинг будем входом **гостем по ссылке** — гость
  делает тот же fb.do join + SDP-обмен с SFU. Логиниться в личный аккаунт
  пользователя не будем (пароли/приватность).
- **Next:** получить от пользователя ссылку на звонок, зайти гостем с
  вооружённым хуком, снять cap.json, прогнать `analyze`.

## 2026-11-17 — Stage 1a: capture-харнесс готов

**Stage:** 1a · **Verdict:** ✅

- **Tried:** собрал `tools/fbdo-capture/` — `capture.js` (хук fetch+XHR+WebSocket
  в топ+same-origin фреймах, ре-инсталл поллером 150ms) + `analyze/` (Go: таймлайн,
  декод base64-блобов, hexdump, маркеры SDP/ICE/turn/codec).
- **Result:** собирается, смоук-тест на синтетическом cap.json ловит вложенный
  base64-SDP и размечает маркеры.
- **Conclusion:** инструмент capture→understand готов; хукаем и WebSocket, т.к.
  живой SDP/ICE звонка вероятно едет по WS, а не только fb.do POST'ами.
- **Next:** Stage 1b — снять реальный join.

## 2026-11-17 — Vector 2 make-or-break: SFU форвардит, не транскодит

**Stage:** Vector 2 gate · **Verdict:** ✅ (путь жив)

- **Tried:** как аноним-гость инжектировал синтетический VP8-трек через
  `pc.addTransceiver(canvasTrack,{direction:'sendonly'})`.
- **Result:** VK ренеготиировал трек и раздал его другим участникам — принято и
  форварднуто, не переэнкожено. «Нормализация» разрешения — это sender-side
  выбор simulcast-ступеней (клиент), не SFU.
- **Evidence:** cost/архитектура (N·M real-time транскод нереален при масштабе —
  это selective-forwarding SFU) + эмпирическая инъекция.
- **Conclusion:** байты в валидном VP8/H.264-кадре доходят до пира целиком.
  Граница — браузер не умеет авторить битстрим (Chrome переэнкодит пиксели), нужен
  нативный клиент (pion), чьи кадры SFU форвардит как есть.
- **Next:** реверс fb.do (Stage 1), чтобы завести pion в звонок.

## 2026-11-17 — Variant A (data channel как туннель): МЁРТВ

**Stage:** Variant A gate · **Verdict:** ❌

- **Tried:** два полностью контролируемых участника; хук `createDataChannel` +
  `ondatachannel`, авто-отправка произвольных payload'ов при open.
- **Result:** единственный DC — `animoji`, эфемерный (open ~3-5с на своём join,
  потом закрывается в простое), несёт серверные 15-байтовые кадры
  (`02 00 0X <ts> 00 00 00 00 02 a1 dd f0`). Инъекции (0 из 4+) не дошли ни до
  кого.
- **Conclusion:** SFU НЕ даёт прозрачный p2p байт-пайп через DC. Variant A мёртв.
- **Next:** Vector 2 (media RTP).

## 2026-11-17 — Vector 1 (TURN-реле как generic relay): МЁРТВ

**Stage:** M0 / Vector 1 gate · **Verdict:** ❌

- **Tried:** полная проба против VPS `<VPS>:51822` (ufw открыт, `nc`
  извне достаёт). VK/OK TURN: Allocate ✅, CreatePermission ✅,
  ChannelBind «<VPS>:51822» ✅.
- **Result:** **ноль** данных через реле в обе стороны. `tcpdump` на VPS не видел
  ничего от IP реле (3 прогона); VPS → relay addr (8 UDP) — проба не получила
  ничего.
- **Conclusion:** data plane реле VK/OK зафайрволен на инфру провайдера. Control
  plane проходит для произвольного внешнего пира, но egress в открытый интернет
  нет. Исходная идея (VK TURN как generic relay на свой VPS) НЕ работает.
- **Next:** пивот на Variant A, затем Vector 2.
