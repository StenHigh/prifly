## ADDED Requirements

### Requirement: Изменение лимита эпика имеет собственные версии запроса и состояния

Core SHALL публиковать capability `epic_parallelism_control`, схему `EpicParallelismCommandV1` для `epic-parallelism-command/1` и схему `EpicStateV2` для `epic-state/2`. Действующий лимит SHALL храниться отдельным полем `parallelism` в `epic-state/2`. Исходный лимит остаётся в `epic-plan/1`. Существующие формы эпика, хоста и Run MUST сохранять опубликованные версии и формы.

#### Scenario: Действующий эпик с первой версией состояния

- **WHEN** новый Core читает эпик в `epic-state/1`
- **THEN** Core использует лимит утверждённого плана
- **AND** команда смены лимита или сверка чата с записью нового статуса `waiting_capacity` обновляет запись до `epic-state/2` с тем же планом
