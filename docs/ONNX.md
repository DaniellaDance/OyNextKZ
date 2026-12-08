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

## Тесты

```bash
go test ./...                                            # без ONNX (по умолчанию)
CGO_ENABLED=1 go test -tags onnx ./internal/inference/    # реальный ONNX-инференс
```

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

## CI

`.github/workflows/ci.yml` скачивает ONNX Runtime 1.32.0, прогоняет
`go test -tags onnx ./internal/inference/` (тесты падают, если путь сломан, а не
скипаются) и собирает `go build -tags onnx ./...`.
