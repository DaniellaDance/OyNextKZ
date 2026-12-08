"""Export a Kazakh-capable ASR model to the ONNX contract expected by Go.

The Go side (internal/speech) expects:
  - input  "audio": float32 [1, N] mono PCM at 16 kHz
  - output "logits": float32 [1, T, V]
  - vocab file: one token per line, blank at index 0

Recommended path: fine-tune whisper-small on Kazakh Common Voice, then export
with the HuggingFace optimum toolkit. whisper.cpp / faster-whisper exports also
work as long as the input/output names and shapes above are preserved.

Example (after fine-tuning):
    optimum-cli export onnx \\
        --model ./whisper-kk --task automatic-speech-recognition \\
        --device cpu ./asr-onnx
    # rename / adjust IO names to "audio" / "logits" if necessary
"""

import json
import os


def write_vocab(path: str, tokens: list[str]) -> None:
    os.makedirs(os.path.dirname(path) or ".", exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        for tok in tokens:
            f.write(tok + "\n")


if __name__ == "__main__":
    # Minimal sanity check: emit a starter vocab for Kazakh + Russian + English.
    starter = ["<blank>"] + list("абвгдеёжзийклмнопрстуфхцчшщъыьэюяәғқңөұүһі")
    starter += ["▁" + w for w in ["және", "мен", "үшін", "бұл", "қазақстан", "and", "the", "of"]]
    write_vocab("ml/asr/vocab.txt", starter)
    print("starter vocab written to ml/asr/vocab.txt")
    print("tokens:", len(starter))
    with open("ml/asr/contract.json", "w", encoding="utf-8") as f:
        json.dump({"input": "audio", "output": "logits", "sample_rate": 16000, "blank_index": 0}, f, indent=2)
