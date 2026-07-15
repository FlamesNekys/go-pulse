# Self-hosted Kafka для Pulse — пошаговый ран-бук

> Чтобы ничего не забыть при разворачивании собственного Kafka под прод.
> Pulse использует Kafka как шину доменных событий (не как долговременное
> хранилище): продюсер — `pulse-api`, консьюмеры — `pulse-notifier`
> (`pulse.completions.v1`) и `pulse-bot`/sender (`pulse.notifications.v1`).
> Apache Kafka 4.x работает в режиме **KRaft** (без ZooKeeper).

---

## 0. Что именно нужно Pulse от Kafka

**Топики (создать заранее, авто-создание в проде выключить):**

| Топик | Кто пишет | Кто читает | Назначение |
|---|---|---|---|
| `pulse.completions.v1` | pulse-api, pulse-bot | pulse-notifier (group `pulse-notifier`) | чек-ины привычек |
| `pulse.completions.dlq.v1` | notifier (на permanent-error) | вручную/алерты | DLQ чек-инов |
| `pulse.notifications.v1` | notifier | pulse-bot sender (group `pulse-sender`) | запросы на уведомления |
| `pulse.notifications.dlq.v1` | sender | вручную/алерты | DLQ уведомлений |

**ENV сервисов** (`internal/config`): `PULSE_KAFKA_BROKER` (список `host:9092,host:9092`),
`PULSE_KAFKA_COMPLETIONS_TOPIC`, `PULSE_KAFKA_NOTIFICATIONS_TOPIC`,
`PULSE_KAFKA_DLQ`, `PULSE_KAFKA_NOTIFICATIONS_DLQ`, `PULSE_KAFKA_GROUP`
(=`pulse-notifier`), `PULSE_KAFKA_SENDER_GROUP` (=`pulse-sender`). Значения по
умолчанию — в `config.go`; в проде задать явно.

**Нагрузка** — низкая (события чек-инов/уведомлений), поэтому 3 партиции на топик
и RF=3 (на 3-нодовом кластере) с запасом. Ключ сообщений — `habitID`/`userID`
(упорядочивание по привычке/юзеру внутри партиции сохраняется).

---

## 1. Выбор топологии

- **Dev / малый прод:** 1 нода (broker+controller). Нет отказоустойчивости —
  падение ноды = простой шины. RF=1. (Это то, что уже есть в
  `deploy/k8s/local/deps.yaml` и docker-compose.)
- **Прод (рекомендуется):** **3 ноды** combined `broker,controller` (кворум
  controller-ов нечётный → 3). Переживает падение 1 ноды. RF=3, min.insync=2.

Ниже — прод-путь на 3 нодах. Для 1 ноды — те же шаги с одной нодой, RF=1,
`min.insync.replicas=1`.

---

## 2. Предпосылки

- 3 VM/хоста (или 3 пода StatefulSet в k8s), Java 17+ в комплекте образа
  `apache/kafka:4.0.2` (или новее на июль 2026 — **сверить актуальную версию 4.x
  на kafka.apache.org**, не брать из головы).
- Персистентный диск на каждую ноду под `/var/lib/kafka/data` (KRaft хранит и
  данные, и метаданные там). SSD, ≥ 20–50 ГБ (при коротком retention хватит).
- Сетевой доступ между нодами по портам **9092** (клиент/inter-broker) и **9093**
  (controller). Клиенты (pulse-*) ходят на 9092.
- Синхронизированное время (chrony/ntp).

---

## 3. Сгенерировать Cluster ID (один на весь кластер)

```bash
# любой из образов kafka
KAFKA_CLUSTER_ID=$(docker run --rm apache/kafka:4.0.2 /opt/kafka/bin/kafka-storage.sh random-uuid)
echo "$KAFKA_CLUSTER_ID"   # сохранить — одинаковый для ВСЕХ нод
```

---

## 4. Конфигурация нод (KRaft, combined mode)

На каждой ноде `i ∈ {1,2,3}` задать (через ENV образа `apache/kafka` или
`server.properties`). Отличаются только `NODE_ID` и `advertised.listeners`.

```properties
# --- общее для всех нод ---
process.roles=broker,controller
controller.listener.names=CONTROLLER
listener.security.protocol.map=CONTROLLER:SASL_SSL,BROKER:SASL_SSL   # прод: TLS+SASL (см. §7)
inter.broker.listener.name=BROKER
# кворум контроллеров: id@host:9093 через запятую (ВСЕ 3 ноды)
controller.quorum.voters=1@kafka-1:9093,2@kafka-2:9093,3@kafka-3:9093
log.dirs=/var/lib/kafka/data

# отказоустойчивость
default.replication.factor=3
offsets.topic.replication.factor=3
transaction.state.log.replication.factor=3
transaction.state.log.min.isr=2
min.insync.replicas=2

# в ПРОДЕ выключить авто-создание топиков (создаём явно, §6)
auto.create.topics.enable=false

# retention шины (события живут коротко — это не БД). Настроить под нужды:
log.retention.hours=168          # 7 дней (или меньше)
log.segment.bytes=536870912      # 512 MiB

# --- на каждой ноде своё ---
node.id=1                                            # 1 / 2 / 3
listeners=BROKER://:9092,CONTROLLER://:9093
advertised.listeners=BROKER://kafka-1:9092           # хост, по которому клиенты видят ноду
```

> В образе `apache/kafka` те же ключи задаются ENV с префиксом `KAFKA_` и
> `.`→`_` в верхнем регистре (`KAFKA_PROCESS_ROLES`, `KAFKA_CONTROLLER_QUORUM_VOTERS`
> и т.д.) — см. пример в `deploy/k8s/local/deps.yaml`.

### Форматирование хранилища (ОДИН раз на ноду, до первого старта)

```bash
/opt/kafka/bin/kafka-storage.sh format \
  -t "$KAFKA_CLUSTER_ID" \
  -c /opt/kafka/config/server.properties \
  --ignore-formatted
```

Затем запустить брокер (`kafka-server-start.sh` / под StatefulSet).

---

## 5. Разворачивание

### Вариант A — Kubernetes (StatefulSet, 3 реплики)

1. Headless Service `kafka` (`clusterIP: None`) + стабильные DNS-имена
   `kafka-0..2.kafka.<ns>.svc`.
2. StatefulSet: `replicas: 3`, `volumeClaimTemplates` на `/var/lib/kafka/data`,
   ENV из §4 (NODE_ID из ordinal, `advertised.listeners` на pod-DNS).
   `controller.quorum.voters` = `0@kafka-0...:9093,1@kafka-1...:9093,2@kafka-2...:9093`.
3. InitContainer с `kafka-storage.sh format --ignore-formatted` (идемпотентно).
4. PodDisruptionBudget `minAvailable: 2`; anti-affinity по нодам.
5. Клиенты (pulse-api/notifier/bot) → `PULSE_KAFKA_BROKER=kafka-0.kafka:9092,kafka-1.kafka:9092,kafka-2.kafka:9092`.

> Проще и надёжнее — готовый оператор (**Strimzi**): описываешь `Kafka` CRD (KRaft,
> 3 replicas, storage, listeners с TLS/SASL), оператор сам делает StatefulSet,
> сертификаты, ролловер. Для прода — рекомендую Strimzi вместо ручного StatefulSet.

### Вариант B — docker-compose / systemd (bare VMs)

- 3 контейнера/сервиса `apache/kafka:4.0.2`, у каждого свой `KAFKA_NODE_ID`,
  `KAFKA_ADVERTISED_LISTENERS`, общий `CLUSTER_ID` и `controller.quorum.voters`.
- Персистентный volume на `/var/lib/kafka/data`.
- Автозапуск (restart: always / systemd unit).

---

## 6. Создать топики (явно, до запуска сервисов)

```bash
BROKER=kafka-1:9092    # любой брокер
K=/opt/kafka/bin/kafka-topics.sh

for T in pulse.completions.v1 pulse.notifications.v1; do
  $K --bootstrap-server $BROKER --create --if-not-exists \
     --topic $T --partitions 3 --replication-factor 3 \
     --config min.insync.replicas=2 --config retention.ms=604800000   # 7d
done

# DLQ — держать дольше (разбор инцидентов), можно RF=3, 1 партиция
for T in pulse.completions.dlq.v1 pulse.notifications.dlq.v1; do
  $K --bootstrap-server $BROKER --create --if-not-exists \
     --topic $T --partitions 1 --replication-factor 3 \
     --config retention.ms=2592000000   # 30d
done

$K --bootstrap-server $BROKER --list          # проверка
```

> В проде оставить `auto.create.topics.enable=false`, чтобы опечатка в имени
> топика не плодила «левые» топики.

---

## 7. Безопасность (прод — обязательно)

- **TLS** на listener-ах (шифрование в транзите): свои CA + брокерные серты,
  клиентам — truststore. У Strimzi — из коробки.
- **SASL** (аутентификация клиентов): `SCRAM-SHA-512` (пользователи
  `pulse-api`, `pulse-notifier`, `pulse-bot`) или mTLS.
- **ACL**: продюсер-права на `pulse.*` только у нужных сервисов; консьюмер-группы
  `pulse-notifier`/`pulse-sender` — только read по своим топикам.
- Клиент Go (`segmentio/kafka-go`) поддерживает SASL/TLS — прокинуть в
  `internal/events` (Dialer с TLS + SASLMechanism). **Сверить API версии
  `kafka-go` из `go.mod`.**
- Секреты (пароли SCRAM, серты) — в k8s Secret / vault, НЕ в манифестах/ENV в открытую.

---

## 8. Наблюдаемость и эксплуатация

- **Метрики**: JMX exporter → Prometheus (под lag консьюмер-групп, under-replicated
  partitions, ISR, disk). Алерты: `UnderReplicatedPartitions > 0`,
  `OfflinePartitionsCount > 0`, растущий consumer lag, диск > 80%.
- **Consumer lag**: `kafka-consumer-groups.sh --bootstrap-server $BROKER --describe --group pulse-notifier` (и `pulse-sender`).
- **DLQ**: настроить алерт на непустой `*.dlq.v1`; разбор — вручную (перелив/фикс).
- **Retention** — держать коротким (события эфемерны); диск не должен заполняться.
- **Ролловер/апгрейд** — по одной ноде, ждать восстановления ISR между нодами
  (`min.insync.replicas=2` гарантирует доступность записи при 1 недоступной).

---

## 9. Проверка e2e

```bash
# продьюс тестового сообщения и чтение
kafka-console-producer.sh  --bootstrap-server $BROKER --topic pulse.completions.v1
kafka-console-consumer.sh  --bootstrap-server $BROKER --topic pulse.completions.v1 --from-beginning --max-messages 1

# затем: поднять pulse-api/notifier/bot с PULSE_KAFKA_BROKER=<брокеры>,
# сделать чек-ин → проверить, что notifier обработал (лог/метрики), lag=0.
```

---

## 10. Чек-лист «ничего не забыть»

- [ ] Актуальная версия Kafka 4.x (сверить на kafka.apache.org, не по памяти).
- [ ] `CLUSTER_ID` сгенерён один раз, одинаков на всех нодах.
- [ ] 3 combined-ноды, `controller.quorum.voters` перечисляет все 3.
- [ ] `advertised.listeners` = реальный DNS/хост каждой ноды (частая ошибка).
- [ ] Персистентные диски под `/var/lib/kafka/data`, format сделан.
- [ ] 4 топика созданы явно; `auto.create.topics.enable=false` в проде.
- [ ] RF=3, `min.insync.replicas=2`, offsets/txn RF=3.
- [ ] TLS + SASL + ACL; секреты в vault/Secret.
- [ ] `PULSE_KAFKA_BROKER` у pulse-api/notifier/bot указывает на все брокеры.
- [ ] Клиент `kafka-go` настроен на SASL/TLS (сверить API по `go.mod`).
- [ ] Метрики/алерты (lag, under-replicated, disk, DLQ) подключены.
- [ ] Проверен e2e: чек-ин → notifier обработал, lag=0, DLQ пуст.

> Замечание: если у тебя был конкретный «план по хостингам» (число нод, облако,
> managed vs self — я в этой сессии его не фиксировал) — скинь детали, адаптирую
> этот ран-бук под него (например, managed MSK/Confluent vs bare-metal).
