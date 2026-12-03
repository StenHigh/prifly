## ADDED Requirements

### Requirement: Project CLI меняет лимит активного эпика

CLI SHALL предоставлять `project epic set-parallelism --run RUN_ID --parallelism N --expected-version VERSION --command-id ID`. Команда SHALL записывать результат через механизм квитанций Authority. `project epic show` и снимки хоста SHALL возвращать действующий лимит в существующем поле `parallelism`.

#### Scenario: Оператор проверяет новый лимит

- **WHEN** оператор читает версию эпика, меняет лимит и снова читает эпик
- **THEN** команда сообщает принятый лимит и версию в квитанции
- **AND** чтение показывает новый лимит и прежний Run оркестратора
