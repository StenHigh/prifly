## ADDED Requirements

### Requirement: Результат снятия Run
Полный монитор MUST вернуть HTTP 410 и код run_retired для снятого Run после проверки доступа.

#### Scenario: Сохранённая ссылка
- **WHEN** оператор открывает снятый Run
- **THEN** API сообщает run_retired.
