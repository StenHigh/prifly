# Эпик без Git

Запустите пример из корня Core. Нужны Python 3, Node.js и Core 0.13.96+ с `epic_orchestration` и `epic_resource_wait`.

```sh
go build -o /tmp/prifly-epic ./cmd/prifly
python3 -B examples/workflows/epic-artifacts/demo.py /tmp/prifly-epic
```

```text
     ┌─ B ─┐
A ───┤     ├── D
     └─ C ─┘
```

1. Хост теряет ответ после создания чата A. Новый процесс восстанавливает тот же чат. Задача A ждёт выбор запуска в том же чате. После допуска повтор `project start` возвращает тот же Run A.
2. A публикует отчёт. Два отдельных чата получают задачи B и C.
3. B занимает ресурс `heavy`. C ждёт этот ресурс в уже принятом Run.
4. Новый процесс хоста читает ожидание. После освобождения ресурса он продолжает C с тем же Run ID.
5. D получает отчёты B и C после их подтверждения.

Сценарий вызывает публичный CLI с отдельной временной authority. Укажите новый путь в `PRIFLY_EPIC_EXAMPLE_DIR`, чтобы сохранить файлы и квитанции.

После прогона можно прочитать граф из сохранённой authority. Подставьте путь из `PRIFLY_EPIC_EXAMPLE_DIR`.

```sh
EPIC_RUN=$(python3 -c 'import json, sys; print(json.load(open(sys.argv[1]))["orchestrator_run_id"])' "$PRIFLY_EPIC_EXAMPLE_DIR/epic.json")
/tmp/prifly-epic project epic show --repository "$PRIFLY_EPIC_EXAMPLE_DIR/project" --run "$EPIC_RUN" --json
```

В Full откройте **Эпики** и найдите тот же Run оркестратора. Если тестовый проект ещё не виден в каталоге, запустите монитор с `--scan-root "$PRIFLY_EPIC_EXAMPLE_DIR"`.
[Справочник оператора](../../operations/epics.md#наблюдение-в-full) показывает, как открыть результат, шаг и попытку задачи.
