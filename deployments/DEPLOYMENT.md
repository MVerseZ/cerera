# Руководство по деплою ноды Cerera

Актуально для ветки `master` (Go 1.27+, Chain ID публичного альфа-тестнета **133707331**, P2P-порт **31100**, подписи ML-DSA-44).

## 1. Требования

**Для сборки из исходников:**
- Go **1.27.0+**
- Git
- GNU Make (опционально)
- Docker + Docker Compose v2 (для контейнерного деплоя)

**Сетевые порты на сервере:**
- `31100/tcp` — P2P-сеть ICENet (открыт наружу)
- `80/tcp` и `443/tcp` — HTTP → HTTPS через nginx (открыт наружу)
- `8080/tcp` (или `1337/tcp`) — локальный JSON-RPC ноды (наружу не открывается; nginx проксирует на `127.0.0.1`)

## 2. Подготовка конфигурации публичной сети

1. Скопируйте шаблон `deployments/config.public.json` в рабочий каталог данных, например `/var/lib/cerera/config.json`.
2. Укажите в `SEED_NODES` (или переменной окружения `SEED_NODES`) адреса сид-нод **с суффиксом `/p2p/<PeerID>`**:
   ```bash
   export SEED_NODES="/ip4/<seed-ip>/tcp/31100/p2p/<seed-peer-id>"
   ```
3. Для валидаторов/сидов публичной сети задайте `ICE_DEV_VALIDATORS=0` и `ICE_VALIDATORS="<peer-id-1>,<peer-id-2>,..."`. Обычным нодам-наблюдателям достаточно `ICE_DEV_VALIDATORS=0`.
4. Кран: на обычных нодах `FAUCET.Enabled = false`. Адрес `FAUCET.SignerAddress` должен быть **одинаковым на всех нодах сети** (объявляется оператором альфа-теста). На faucet-ноде задайте `FAUCET.KeyPath` (или env `FAUCET_KEY_PATH`) — путь к PEM-файлу выделенного ключа крана; нода не стартует, если адрес ключа не совпадает с `SignerAddress`. Без `KeyPath` кран подписывается ключом identity ноды (старое поведение). Права на ключ — `0600`.
5. Если на сервере остались данные от старых dev-сборок (`chain.dat`, `vault/`), перед первым запуском обновлённой ноды **удалите их** — формат подписи транзакций и baseline vault изменился.

## 3. Вариант A: systemd + бинарник из исходников

```bash
# 1. Клонирование и проверка
git clone https://github.com/MVerseZ/cerera.git
cd cerera
make ci          # go vet, проверка границ импортов, go test -race ./...
make build       # собирает ./bin/cerera и ./bin/cereractl

# 2. Установка бинарников и ключа ноды
sudo install -m 0755 bin/cerera bin/cereractl /usr/local/bin/
sudo useradd -r -m -d /var/lib/cerera cerera
sudo mkdir -p /var/lib/cerera /etc/cerera
sudo cp deployments/config.public.json /var/lib/cerera/config.json
sudo -u cerera /usr/local/bin/cerera --data-dir /var/lib/cerera --key /etc/cerera/nodekey.pem --miner=false &
sleep 3 && sudo kill %1   # первый запуск создаст ключ 0600 и config.json
```

Создайте `/etc/systemd/system/cerera.service`:

```ini
[Unit]
Description=Cerera Blockchain Node
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=cerera
Group=cerera
Environment=SEED_NODES=/ip4/<seed-ip>/tcp/31100/p2p/<seed-peer-id>
Environment=ICE_DEV_VALIDATORS=0
Environment=ICE_VALIDATORS=<peer-id-1>,<peer-id-2>,<peer-id-3>
ExecStart=/usr/local/bin/cerera \
    --mode=p2p \
    --data-dir=/var/lib/cerera \
    --key=/etc/cerera/nodekey.pem \
    --port=31100 \
    --http=8080 \
    --miner=true \
    --log-level=info \
    --log-max-size=100 \
    --log-max-backups=3
Restart=always
RestartSec=5
NoNewPrivileges=true
ProtectSystem=strict
ReadWritePaths=/var/lib/cerera
PrivateTmp=true

[Install]
WantedBy=multi-user.target
```

Запуск и проверка:

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now cerera
sudo systemctl status cerera
journalctl -u cerera -f
```

Встроенная ротация логов ограничивает `logfile` в `/var/lib/cerera` 100 МиБ и 3 архивами. Для JSON-RPC в `config.json` задайте `SEC.HTTP.BindAddr: "127.0.0.1"` (и `SEC.HTTP.AuthToken`, если обращаетесь напрямую без nginx).

## 4. Вариант B: Docker Compose (нода + мониторинг + nginx)

```bash
cd cerera

# Обязательные переменные окружения
export GF_SECURITY_ADMIN_PASSWORD='<strong-password>'
export CERERA_PUBLIC_URL='https://<your-domain-or-ip>'
export SEED_NODES='/ip4/<seed-ip>/tcp/31100/p2p/<seed-peer-id>'
export ICE_VALIDATORS='<peer-id-1>,<peer-id-2>,<peer-id-3>'

# Сертификаты TLS и basic-auth для nginx (ожидаются в /etc/nginx/certs и /etc/nginx/.htpasswd)
docker compose -f deployments/docker-compose-public.yml up -d --build
docker compose -f deployments/docker-compose-public.yml ps
docker logs -f cerera-node1
```

Особенности:
- Контейнер работает от непривилегированного пользователя `cerera`.
- RPC (`1337`), Prometheus (`9090`) и Grafana (`3000`) слушают только `127.0.0.1`.
- Конфигурация `deployments/nginx/cerera.conf` терминирует TLS, ограничивает частоту запросов (`20 r/s`, burst 40) и закрывает `/metrics`, `/grafana/` и `/prometheus/`.
- Для rate limiter внутри ноды за локальным nginx укажите в `config.json`:
  ```json
  "SEC": { "HTTP": { "BindAddr": "127.0.0.1", "RateLimitRPS": 20, "RateLimitBurst": 40, "TrustedProxy": "127.0.0.1" } }
  ```

## 5. Firewall

Открывайте только P2P и HTTPS (HTTP нужен только для редиректа и ACME-валидации):

```bash
# UFW (Ubuntu/Debian)
sudo ufw allow 31100/tcp comment 'Cerera P2P'
sudo ufw allow 80/tcp comment 'HTTP -> HTTPS'
sudo ufw allow 443/tcp comment 'Cerera RPC via nginx'
sudo ufw enable
```

Не открывайте наружу порты `8080`/`1337` (RPC ноды) без необходимости.

## 6. Проверка работы ноды

```bash
# Высота цепочки и Chain ID
curl -s http://127.0.0.1:8080/ -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","method":"cerera.chain.height","params":[],"id":1}'

curl -s http://127.0.0.1:8080/ -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","method":"cerera.chain.getChainId","params":[],"id":1}'

# Если включён AuthToken — добавьте -H "Authorization: Bearer <token>"
# или используйте CLI:
cereractl send --to 0x... --amount 1.25 --http 8080 --auth-token <token>
```

## 7. Резервное копирование и обновление

Бэкап и восстановление через штатный CLI (ноду перед бэкапом рекомендуется остановить):

```bash
cereractl backup --data-dir /var/lib/cerera --node-key /etc/cerera/nodekey.pem --output /var/backups/cerera-$(date +%F).tar.gz
cereractl restore --data-dir /var/lib/cerera --input /var/backups/cerera-YYYY-MM-DD.tar.gz --force
```

Обновление ноды:

```bash
git pull origin master
make ci && make build
sudo install -m 0755 bin/cerera bin/cereractl /usr/local/bin/
sudo systemctl restart cerera
```

> При обновлении, меняющем формат подписи транзакций или схему состояния, оператор сети объявляет необходимость сброса `chain.dat` и `vault/` перед стартом новой версии.

## 8. Диагностика

| Симптом | Причина и решение |
|---|---|
| `config chain ID ... does not match` | В `config.json` остался старый `ChainID` (например, `11`). Удалите `config.json` или укажите `133707331` |
| `Failed to connect to bootstrap ... empty peer ID` | В `SEED_NODES` нет `/p2p/<PeerID>` — скопируйте полный multiaddr из стартового лога сид-ноды |
| `faucet signer is not configured` | Кран вызывается на ноде без ключа крана или `FAUCET.Enabled: false` — используйте публичный endpoint крана |
| `401 unauthorized` | Не передан `Authorization: Bearer <token>` (в `cereractl` используйте `--auth-token` или `CERERA_AUTH_TOKEN`) |
| `429 rate limit exceeded` | Сработал лимитер nginx или `SEC.HTTP.RateLimitRPS` |
| Нода не финализирует блоки | Проверьте, что пиры авторизованы в `ICE_VALIDATORS`, а ваш `PeerID` совпадает на всех валидаторах |

## 9. Справка по флагам `cerera`

```text
--port string            P2P-порт ICENet (default "31000"; в публичной сети 31100)
--key string             Путь к PEM-ключу ноды (default ddddd.nodekey.pem)
--mode string            Режим: server, client, p2p (default "server")
--http int               Порт JSON-RPC / WebSocket /metrics (default 8080)
--miner bool             Включить PoW-майнинг (default true)
--mem bool               Хранение в памяти (default false)
--data-dir string        Каталог chain.dat, vault/, config.json (или CERERA_DATA_DIR)
--s                      Включить TLS на встроенном HTTP-сервере
--log-level string       debug, info, warn, error (default "info", или CERERA_LOG_LEVEL)
--log-file string        Путь к файлу лога (default <data-dir>/logfile)
--log-max-size int       Максимальный размер лога в МиБ (default 100)
--log-max-backups int    Число хранимых архивов логов (default 3)
```
