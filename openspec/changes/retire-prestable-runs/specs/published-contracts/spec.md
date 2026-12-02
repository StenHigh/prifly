## ADDED Requirements

### Requirement: Переход поколения хранения Run
Core MUST различать снятый и неизвестный идентификатор. Старый бинарник MUST отказаться открыть authority нового поколения.

#### Scenario: Клиент до перехода
- **WHEN** старый Core открывает перешедшую authority
- **THEN** проверка application_id отказывает до исполнения команды.

#### Scenario: Контракты просмотра и результата
- **WHEN** клиент запрашивает `schema RunRetirementReview` или `schema RunRetirementResult`
- **THEN** CLI выдаёт опубликованную схему `run-retirement-review/1` или `run-retirement-result/1` соответственно.

#### Scenario: Повтор команды нового Run
- **WHEN** клиент повторяет принятую команду после перезапуска authority
- **THEN** Core возвращает сохранённую квитанцию с прежним cut. Новый Run сохраняет правила CAS и возобновления своего workflow.
