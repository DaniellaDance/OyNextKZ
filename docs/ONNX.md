# ONNX: runtime и тесты

Go-сервис по умолчанию собирается только на стандартной библиотеке и использует
эвристический скорер. ONNX-путь включается build-тегом `onnx`.

## Требование к версии ONNX Runtime

Нужен **ONNX Runtime 1.32.0 или новее**. Биндинг `onnxruntime_go v1.38.0`
запрашивает C API версии 31, а её отдают только сборки ORT 1.32+. На 1.20–1.23
загрузка падает с:

```
The requested API version [31] is not available, only API versions [1, 23] are supported in this build.
```

## Установка

- **Linux (x86_64)**

  ```bash
  curl -sSL -o /tmp/ort.tgz \
    https://github.com/microsoft/onnxruntime/releases/download/v1.32.0/onnxruntime-linux-x64-1.32.0.tgz
  tar xzf /tmp/ort.tgz -C /tmp
  export OYNEXT_ONNXRUNTIME_LIB=/tmp/onnxruntime-linux-x64-1.32.0/lib/libonnxruntime.so.1.32.0
  ```

  Либо скопируйте `libonnxruntime.so*` в `/usr/local/lib` и выполните `ldconfig`,
  тогда переменная не нужна.

- **macOS**: `brew install onnxruntime` (нужна свежая формула, 1.32+).
- **Windows**: скачайте `onnxruntime-win-x64-1.32.0.zip`, распакуйте и добавьте
  каталог `lib` в `PATH`.

## Тесты ранкера

```bash
go test ./...                                            # без ONNX (по умолчанию)
CGO_ENABLED=1 go test -tags onnx ./internal/inference/    # реальный ONNX-инференс
```

## Обученная модель ранкера

```bash
pip install -r ml/requirements.txt
python3 ml/train.py          # синтетические данные, пишет ml/models/ranker.onnx
```

`ml/train.py` обучает логистическую регрессию, экспортирует её в ONNX и приводит
граф к контракту Go-сервиса: выход обрезается до положительного класса и получает
имя `output` формы `[N,1]` (skl2onnx по умолчанию отдаёт `probabilities [N,2]` и
`label`). Значения на выходе — сигмоида, то есть вероятность в `[0,1]`. Рядом
лежит `ml/models/ranker.meta.json` с порядком признаков и AUC.

Чтобы тесты шли на обученной модели, задайте `OYNEXT_ONNX_MODEL`:

```bash
CGO_ENABLED=1 OYNEXT_ONNXRUNTIME_LIB=/path/libonnxruntime.so.1.32.0 \
  OYNEXT_ONNX_MODEL=$PWD/ml/models/ranker.onnx \
  go test -count=1 -v -tags onnx ./internal/inference/
```

## Тестовая модель

ONNX-тесты больше не скипаются: в `internal/inference/testdata/scorer.onnx` лежит
маленькая модель (391 байт) с тем же контрактом, что и у обученного ранкера —
`input [N,14] -> output [N,1]`. Пересобрать её:

```bash
pip install onnx numpy
python3 ml/make_test_model.py   # пишет internal/inference/testdata/scorer.onnx
```

Скип остаётся только один — если на машине нет `libonnxruntime` нужной версии;
в этом случае тест печатает, что именно поставить. Чтобы прогнать тесты на
обученной модели, задайте `OYNEXT_ONNX_MODEL`.

## ASR (распознавание речи)

Контракт шва `internal/speech`: вход `audio` float32 `[1,N]` (PCM 16 кГц),
выход `logits` float32 `[1,T,V]`, словарь — по одному токену в строке, blank
под индексом 0. Модель должна содержать фронтенд (mel filterbank) внутри графа.

Артефакты в репозитории:

- `ml/asr/vocab.txt` — стартовый словарь: blank + кириллица (kk/ru, включая
  ә ғ қ ң ө ұ ү һ і) + несколько `▁`-слов. Генерируется `python3 ml/asr/export_onnx.py`.
- `internal/speech/testdata/asr.onnx` — детерминированная CTC-заглушка (2 КБ):
  выдаёт фиксированное выравнивание, которое жадно декодируется в «қазақ».
  Это **не распознавание речи**, а контрактный тест: WAV → ONNX → CTC → текст.
  Пересобрать: `python3 ml/asr/make_test_model.py`.

Тесты (не скипаются, если есть `libonnxruntime` 1.32+):

```bash
CGO_ENABLED=1 go test -tags onnx ./internal/speech/
```

Они проверяют декодирование WAV 16 кГц и 22.05 кГц, отказ на битом аудио и
сохранение поведения `503 asr_unavailable` без модели.

Реальное казахское распознавание пока не подключено: нужен файл, обученный по
инструкции в `ml/asr/export_onnx.py` (fine-tune Whisper на Kazakh Common Voice,
экспорт в ONNX), затем `OYNEXT_ASR_MODEL` и `OYNEXT_ASR_VOCAB`. Заглушка в
`testdata` для этого не подходит.

## CI

`.github/workflows/ci.yml` скачивает ONNX Runtime 1.32.0 и прогоняет
`go test -tags onnx ./internal/inference/ ./internal/speech/` — тесты падают, если
путь сломан, а не скипаются. Затем собирает `go build -tags onnx ./...`.

Отдельная job `ml` на каждом push проверяет сам экспорт: ставит
`ml/requirements.txt`, запускает `python3 ml/train.py`, проверяет, что
`ml/models/ranker.onnx` создан, и прогоняет ONNX-тесты ранкера с
`OYNEXT_ONNX_MODEL=ml/models/ranker.onnx`. Так тесты идут на обученной модели,
а не на маленькой `testdata/scorer.onnx`. Локально то же самое:

```bash
pip install -r ml/requirements.txt
python3 ml/train.py
CGO_ENABLED=1 OYNEXT_ONNXRUNTIME_LIB=/path/libonnxruntime.so.1.32.0 \
  OYNEXT_ONNX_MODEL=$PWD/ml/models/ranker.onnx \
  go test -count=1 -v -tags onnx ./internal/inference/
```
