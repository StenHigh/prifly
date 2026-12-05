# Исходные замеры предрелизных проверок

Дата замеров — 3 декабря 2026 года. Коммит `0da0dda52dfe3f185cae7930d6fceeaa729eda67` вошёл в `main` через PR #67. Тег выпуска — `v0.13.109`. [Коммит](https://github.com/StenHigh/prifly/commit/0da0dda52dfe3f185cae7930d6fceeaa729eda67) · [Выпуск](https://github.com/StenHigh/prifly/releases/tag/v0.13.109)

## GitHub Actions

Оба workflow прошли с первой попытки на указанном SHA. Задачи `qualify` работали на GitHub-hosted `ubuntu-latest`. Лог показывает Ubuntu 26.04 и Go 1.27.4 linux/amd64. В шаге race был hit кэша Actions по ключу `go.sum`. Лог также показывает загрузку нескольких зависимостей и выполнение тестов с указанными временами пакетов.

| Показатель | Секунды | Время |
|---|---:|---:|
| `verify`, от старта workflow до завершения | 178 | 2:58 |
| `verify`, от начала первой задачи до конца последней | 174 | 2:54 |
| `qualify`, от старта workflow до завершения | 1831 | 30:31 |
| Задача `race` | 1816 | 30:16 |
| Шаг `Race detector suite` | 1806 | 30:06 |
| Задача `e2e` | 673 | 11:13 |
| Шаг `End-to-end checks` | 541 | 9:01 |
| Проверка совместимости attachments с prestable Core | 68 | 1:08 |
| Возобновление owner attempts из Core v0.13.107 | 49 | 0:49 |

Первичная метрика для сравнения — время полного `qualify`. Этапы `race` и `e2e` выполнялись параллельно. Время workflow рассчитано от `run_started_at` до `updated_at` завершённого запуска. Длительность задач и шагов рассчитана по их `started_at` и `completed_at`. [verify 47171227792](https://github.com/StenHigh/prifly/actions/runs/47171227792) · [qualify 47171292005](https://github.com/StenHigh/prifly/actions/runs/47171292005)

### Race по пакетам

| Пакет | Секунды |
|---|---:|
| `cmd/prifly` | 1686.487 |
| `internal/runtime` | 1077.385 |
| `internal/local` | 60.988 |
| `internal/flow` | 48.498 |
| `internal/testguard` | 7.760 |
| `internal/release` | 1.594 |

Время взято из строк `ok` в выводе `go test -race`. Пакеты могли выполняться одновременно. Для оценки разброса есть предыдущий успешный `qualify`. Он занял 21:20 на другом SHA `a3938e529dbab16921707c763ced474da4f74db9` и другой ревизии образа runner. На нём CLI занял 1170.844 с, runtime — 773.699 с. [Лог race](https://github.com/StenHigh/prifly/actions/runs/47171292005/job/144485180022) · [Предыдущий qualify](https://github.com/StenHigh/prifly/actions/runs/47127093188)

### Длительный сценарий e2e

`verify-workflow-composition.py` занял около **214,5 с**. Это оценка между последней строкой `PASS` предыдущего сценария и строкой завершения отчёта о композиции. Основной шаг e2e также включает сборку CLI. [Лог e2e](https://github.com/StenHigh/prifly/actions/runs/47171292005/job/144485179732)

## Локальная выборка

Три прогона на одном Linux/amd64 хосте с Go 1.27.4 и четырьмя доступными CPU. Дерево исходников совпадало с деревом коммита выпуска. Оба пакета запускались одним `go test` через `test/e2e/go_test_environment.py`. Флаги — `-count=1 -run "$pattern" -json`. Во втором и третьем прогоне добавлялся `-race`. Третий прогон получил `GORACE=atexit_sleep_ms=0`. Все выбранные тесты прошли.

```sh
pattern='^(TestNamedWorktreeConcurrentCLIProcessesFromPublishedExample|TestCLIProjectTimedMixedDecisionResumesWithoutGit|TestProjectUnifiedPublishedFourBytes|TestCLIContinuationTakesOverTheSourceTree|TestEpicBindingOnlyAcceptsRecordedContinuation|TestOwnerAttemptSeries)$'
python3 -B test/e2e/go_test_environment.py "$GO" test -count=1 -run "$pattern" -json ./cmd/prifly ./internal/runtime
```

| Тест или пакет | Обычный, с | Race, с | Race без паузы при выходе, с |
|---|---:|---:|---:|
| `TestNamedWorktreeConcurrentCLIProcessesFromPublishedExample` | 6.94 | 48.11 | 38.69 |
| `TestCLIContinuationTakesOverTheSourceTree` | 6.32 | 28.19 | 25.08 |
| `TestCLIProjectTimedMixedDecisionResumesWithoutGit` | 4.43 | 14.16 | 15.95 |
| `TestOwnerAttemptSeries/1` | 5.58 | 29.37 | 27.10 |
| `TestOwnerAttemptSeries/3` | 12.21 | 66.47 | 67.63 |
| `TestOwnerAttemptSeries/8` | 24.86 | 196.28 | 198.31 |
| Выборка `cmd/prifly` | 11.418 | 63.436 | 54.840 |
| Выборка `internal/runtime` | 24.894 | 197.519 | 198.481 |

В таблице значения `Elapsed` событий `pass`. Отдельный запуск встроенного вспомогательного процесса CLI с командой `version --json` занял 1.27 и 1.17 с с настройкой по умолчанию. С отключённой паузой он занял 0.17 и 0.26 с. Выборка показывает цену выполнения под race-детектором и влияние паузы на этот процесс. [Настройка Go](https://go.dev/doc/articles/race_detector#Options)

Проверка списка из race-бинария CLI нашла **382** теста верхнего уровня. Текущий алгоритм делит их на **133, 122 и 127** тестов. Каждое имя попало ровно в одну группу. Это проверка покрытия списка перед реализацией.

### Проверка ёмкости

Оба прогона использовали опубликованный Linux-бинарий `v0.13.109` и `fixture_environment.py`. Исходный сценарий с `sleep 12` прошёл за **17,43 с**. Во временной копии первый процесс ждал файл-сигнал. Тест создавал его в `finally` после проверки отказа второго Run. Этот вариант прошёл за **6,20 с** с теми же проверками поведения. [Исходный сценарий](https://github.com/StenHigh/prifly/blob/0da0dda52dfe3f185cae7930d6fceeaa729eda67/test/e2e/verify-capacity.py#L29)

## Как сравнить после реализации

1. После разбиения race и после изменений e2e выполнить прямой полный `qualify` на каждом точном SHA. Использовать принудительный запуск при наличии готового результата.
2. Записать SHA, ссылку и номер попытки, версию Go, образ runner и состояние кэша. Сравнить одинаковые условия или описать различия.
3. Сравнить время полного `qualify` с **1831 с**. Привести также время самой долгой задачи, ожидание runner, сумму длительностей задач и время e2e.
4. Приложить списки проверок и результаты проверки покрытия. При существенном разбросе повторить нужный замер. Сохранить результаты в соседнем `results.md` с отдельными строками для каждого этапа.

```text
этот файл → замер после разбиения race → замер после изменений e2e
                      ↓                               ↓
              сравнение с исходным          сравнение с предыдущим
```
