## ADDED Requirements

### Requirement: Ссылка на снятый Run
Light MUST проверять снятие Run до выдачи сохранённого представления.

#### Scenario: Старое представление
- **WHEN** запрошен отчёт или review снятого Run
- **THEN** Light возвращает HTTP 410 с кодом run_retired.
