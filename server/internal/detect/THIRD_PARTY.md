# Third-party model

`yolox_nano.onnx` is the YOLOX-nano object detector by Megvii Inc., from
https://github.com/Megvii-BaseDetection/YOLOX (release 0.1.1rc0), under the
Apache License 2.0 (see `YOLOX-LICENSE`). It was trained on the COCO
dataset. The file is unchanged and is built into the server binary.

SHA-256: c789161ed43c8269fcd4e67c67eeeb4e80c622da2eb296a20bc6007bd18a0b7d

The server runs it with its own Go code (this package); no ONNX Runtime or
other native library is used.
