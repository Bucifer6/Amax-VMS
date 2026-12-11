#!/usr/bin/env python3
"""Trains the Amax VMS site detector on pictures labelled in the app.

    python train_detector.py amaxvms-training.zip [--epochs 60] [--out amaxvms-detector.zip]

The training kit (Settings > System > Site detector > Download training
kit) holds camera pictures with boxes drawn around the things to find,
such as forklifts or hard hats. This fine-tunes the YOLOX-nano detector
(Apache License 2.0, Megvii) on them, starting from its COCO weights, and
writes amaxvms-detector.zip (detector.onnx and detector.json) to install
in the app: Settings > System > Site detector > Install.

It runs on an NVIDIA graphics card when PyTorch can use one (minutes for a
few hundred pictures) and on the CPU otherwise (much slower). Needs Python
3.10 to 3.12 and:

    pip install torch torchvision      # the CUDA build: see pytorch.org
    pip install setuptools wheel
    pip install --no-deps --no-build-isolation "yolox @ git+https://github.com/Megvii-BaseDetection/YOLOX@6ddff4824372906469a7fae2dc3206c7aa4bbaee"
    pip install loguru thop opencv-python-headless psutil tabulate tqdm onnx numpy
"""

import argparse
import datetime
import json
import math
import os
import random
import sys
import tempfile
import urllib.request
import zipfile

import cv2
import numpy as np
import torch
from torch import nn

SIZE = 416  # the server's detector input
MAX_LABELS = 100
WEIGHTS = "https://github.com/Megvii-BaseDetection/YOLOX/releases/download/0.1.1rc0/yolox_nano.pth"


def read_kit(path):
    """Returns the classes and the train and val samples: (picture, boxes)
    with boxes as class, x0, y0, x1, y1 in pixels."""
    zf = zipfile.ZipFile(path)
    names = set(zf.namelist())
    classes = [c.strip() for c in zf.read("classes.txt").decode().splitlines() if c.strip()]
    splits = {"train": [], "val": []}
    for name in sorted(names):
        parts = name.split("/")
        if len(parts) != 3 or parts[0] != "images" or parts[1] not in splits:
            continue
        img = cv2.imdecode(np.frombuffer(zf.read(name), np.uint8), cv2.IMREAD_COLOR)
        if img is None:
            print("skipping unreadable", name, file=sys.stderr)
            continue
        h, w = img.shape[:2]
        label = "labels/%s/%s.txt" % (parts[1], os.path.splitext(parts[2])[0])
        boxes = []
        if label in names:
            for line in zf.read(label).decode().splitlines():
                f = line.split()
                if len(f) != 5:
                    continue
                c, cx, cy, bw, bh = int(f[0]), *map(float, f[1:])
                boxes.append([c, (cx - bw / 2) * w, (cy - bh / 2) * h, (cx + bw / 2) * w, (cy + bh / 2) * h])
        splits[parts[1]].append((img, np.array(boxes, np.float32).reshape(-1, 5)))
    return classes, splits["train"], splits["val"]


def letterbox(img, boxes, scale, dx, dy):
    """Scales the picture onto a grey 416x416 canvas at dx, dy, as the
    server does (with dx = dy = 0), moving the boxes with it."""
    h, w = img.shape[:2]
    nw, nh = max(1, int(w * scale)), max(1, int(h * scale))
    canvas = np.full((SIZE, SIZE, 3), 114, np.uint8)
    small = cv2.resize(img, (nw, nh), interpolation=cv2.INTER_LINEAR)
    x0, y0 = max(dx, 0), max(dy, 0)
    x1, y1 = min(dx + nw, SIZE), min(dy + nh, SIZE)
    if x1 > x0 and y1 > y0:
        canvas[y0:y1, x0:x1] = small[y0 - dy:y1 - dy, x0 - dx:x1 - dx]
    b = boxes.copy()
    b[:, 1:] *= scale
    b[:, [1, 3]] += dx
    b[:, [2, 4]] += dy
    b[:, [1, 3]] = b[:, [1, 3]].clip(0, SIZE)
    b[:, [2, 4]] = b[:, [2, 4]].clip(0, SIZE)
    keep = ((b[:, 3] - b[:, 1]) > 2) & ((b[:, 4] - b[:, 2]) > 2)
    return canvas, b[keep]


def augment(img, boxes):
    h, w = img.shape[:2]
    fit = min(SIZE / w, SIZE / h)
    scale = fit * random.uniform(0.6, 1.4)
    nw, nh = int(w * scale), int(h * scale)
    dx = random.randint(min(0, SIZE - nw), max(0, SIZE - nw))
    dy = random.randint(min(0, SIZE - nh), max(0, SIZE - nh))
    if random.random() < 0.5:
        img = img[:, ::-1].copy()
        boxes = boxes.copy()
        boxes[:, [1, 3]] = w - boxes[:, [3, 1]]
    out, b = letterbox(img, boxes, scale, dx, dy)
    # Light and colour change between cameras and times of day.
    hsv = cv2.cvtColor(out, cv2.COLOR_BGR2HSV).astype(np.float32)
    hsv[..., 0] = (hsv[..., 0] + random.uniform(-5, 5)) % 180
    hsv[..., 1] *= random.uniform(0.7, 1.3)
    hsv[..., 2] *= random.uniform(0.6, 1.4)
    out = cv2.cvtColor(hsv.clip(0, 255).astype(np.uint8), cv2.COLOR_HSV2BGR)
    return out, b


def as_tensors(batch):
    imgs = torch.zeros(len(batch), 3, SIZE, SIZE)
    targets = torch.zeros(len(batch), MAX_LABELS, 5)
    for i, (img, b) in enumerate(batch):
        # BGR, 0 to 255, as YOLOX was trained and the server feeds it.
        imgs[i] = torch.from_numpy(np.ascontiguousarray(img.transpose(2, 0, 1))).float()
        b = b[:MAX_LABELS]
        if len(b):
            t = torch.from_numpy(b)
            targets[i, : len(b), 0] = t[:, 0]
            targets[i, : len(b), 1] = (t[:, 1] + t[:, 3]) / 2
            targets[i, : len(b), 2] = (t[:, 2] + t[:, 4]) / 2
            targets[i, : len(b), 3] = t[:, 3] - t[:, 1]
            targets[i, : len(b), 4] = t[:, 4] - t[:, 2]
    return imgs, targets


def build(num_classes, weights):
    from yolox.models import YOLOPAFPN, YOLOX, YOLOXHead

    channels = [256, 512, 1024]
    model = YOLOX(
        YOLOPAFPN(0.33, 0.25, in_channels=channels, act="silu", depthwise=True),
        YOLOXHead(num_classes, 0.25, in_channels=channels, act="silu", depthwise=True),
    )
    for m in model.modules():
        if isinstance(m, nn.BatchNorm2d):
            m.eps, m.momentum = 1e-3, 0.03
    model.head.initialize_biases(1e-2)
    if weights:
        state = torch.load(weights, map_location="cpu")
        state = state.get("model", state)
        own = model.state_dict()
        # The class layers differ in size; everything else carries over.
        fit = {k: v for k, v in state.items() if k in own and own[k].shape == v.shape}
        model.load_state_dict(fit, strict=False)
        print("started from COCO weights: %d of %d tensors" % (len(fit), len(own)))
    return model


def ap50(model, samples, num_classes, device):
    """Average precision at 0.5 overlap over the classes, on samples."""
    from yolox.utils import postprocess

    model.eval()
    model.head.decode_in_inference = True
    found = {c: [] for c in range(num_classes)}  # score, hit
    total = {c: 0 for c in range(num_classes)}
    with torch.no_grad():
        for img, boxes in samples:
            h, w = img.shape[:2]
            scale = min(SIZE / w, SIZE / h)
            canvas, b = letterbox(img, boxes, scale, 0, 0)
            x, _ = as_tensors([(canvas, b)])
            out = postprocess(model(x.to(device)), num_classes, 0.01, 0.45)[0]
            truth = {c: [list(r[1:]) for r in b if int(r[0]) == c] for c in range(num_classes)}
            for c in range(num_classes):
                total[c] += len(truth[c])
            used = set()
            if out is None:
                continue
            for r in sorted(out.cpu().numpy().tolist(), key=lambda r: -r[4] * r[5]):
                c, score = int(r[6]), r[4] * r[5]
                best, bi = 0.0, -1
                for i, t in enumerate(truth[c]):
                    ix = max(0, min(r[2], t[2]) - max(r[0], t[0]))
                    iy = max(0, min(r[3], t[3]) - max(r[1], t[1]))
                    inter = ix * iy
                    union = (r[2] - r[0]) * (r[3] - r[1]) + (t[2] - t[0]) * (t[3] - t[1]) - inter
                    if union > 0 and inter / union > best and (c, i, id(img)) not in used:
                        best, bi = inter / union, i
                hit = best >= 0.5
                if hit:
                    used.add((c, bi, id(img)))
                found[c].append((score, hit))
    aps = []
    for c in range(num_classes):
        if total[c] == 0:
            continue
        hits = sorted(found[c], key=lambda s: -s[0])
        tp = np.cumsum([h for _, h in hits]) if hits else np.zeros(0)
        precision = tp / np.arange(1, len(hits) + 1) if hits else np.zeros(0)
        recall = tp / total[c] if hits else np.zeros(0)
        ap, prev = 0.0, 0.0
        for i in range(len(hits)):
            ap += (recall[i] - prev) * precision[i:].max()
            prev = recall[i]
        aps.append(ap)
    model.train()
    return float(np.mean(aps)) if aps else 0.0


def export(model, path):
    model.eval()
    model.head.decode_in_inference = False  # the server decodes
    x = torch.zeros(1, 3, SIZE, SIZE)
    kw = dict(input_names=["images"], output_names=["output"], opset_version=11, do_constant_folding=True)
    try:
        torch.onnx.export(model.cpu(), x, path, dynamo=False, **kw)
    except TypeError:  # PyTorch before 2.5
        torch.onnx.export(model.cpu(), x, path, **kw)
    tidy(path, x.numpy())


# The operations the server's built-in engine runs. ONNX Runtime runs any.
BUILT_IN = {"Conv", "Sigmoid", "Mul", "Add", "Concat", "Slice", "MaxPool", "Resize", "Reshape", "Transpose"}


def tidy(path, x):
    """Works out the parts of the model that never change (shapes, Constant
    nodes) once, so servers without ONNX Runtime can run it too."""
    import onnx
    try:
        import onnxruntime as ort
    except ImportError:
        ort = None
    if ort is not None:
        so = ort.SessionOptions()
        so.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_BASIC
        so.optimized_model_filepath = path + ".basic"
        before = ort.InferenceSession(path, so, providers=["CPUExecutionProvider"])
        want = before.run(None, {"images": x})[0]
        try:
            onnx.checker.check_model(path + ".basic")
            got = ort.InferenceSession(path + ".basic", providers=["CPUExecutionProvider"]).run(None, {"images": x})[0]
            if np.allclose(want, got, atol=1e-4):
                os.replace(path + ".basic", path)
        except Exception as e:  # keep the model as exported
            print("could not simplify the model: %s" % e)
    m = onnx.load(path)
    nodes = []
    for n in m.graph.node:
        if n.op_type == "Constant" and len(n.attribute) == 1 and n.attribute[0].name == "value":
            t = onnx.TensorProto()
            t.CopyFrom(n.attribute[0].t)
            t.name = n.output[0]
            m.graph.initializer.append(t)
        else:
            nodes.append(n)
    del m.graph.node[:]
    m.graph.node.extend(nodes)
    onnx.save(m, path)
    other = sorted({n.op_type for n in m.graph.node} - BUILT_IN)
    if other:
        print("note: the model uses %s, so the server needs ONNX Runtime to run it" % ", ".join(other))


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("kit", help="amaxvms-training.zip from the app")
    ap.add_argument("--epochs", type=int, default=60)
    ap.add_argument("--batch", type=int, default=16)
    ap.add_argument("--out", default="amaxvms-detector.zip")
    ap.add_argument("--weights", default=WEIGHTS, help="YOLOX-nano COCO weights to start from: a URL, a file, or 'none'")
    ap.add_argument("--device", default="", help="cuda or cpu; the default uses a graphics card when there is one")
    ap.add_argument("--seed", type=int, default=0)
    args = ap.parse_args()

    random.seed(args.seed)
    torch.manual_seed(args.seed)
    device = args.device or ("cuda" if torch.cuda.is_available() else "cpu")
    if device == "cpu":
        print("No graphics card PyTorch can use: training on the CPU, which is much slower.", file=sys.stderr)

    classes, train, val = read_kit(args.kit)
    if not classes or not train:
        sys.exit("the kit has no labelled pictures")
    if not val:
        val = train[-max(1, len(train) // 5):]
    print("%d classes (%s), %d pictures to learn from, %d to check with" % (len(classes), ", ".join(classes), len(train), len(val)))

    weights = None
    if args.weights != "none":
        weights = args.weights
        if weights.startswith("https://"):
            weights = os.path.join(tempfile.gettempdir(), "yolox_nano.pth")
            if not os.path.exists(weights):
                print("downloading", args.weights)
                urllib.request.urlretrieve(args.weights, weights + ".part")
                os.replace(weights + ".part", weights)
    model = build(len(classes), weights).to(device)
    model.train()

    batch = min(args.batch, len(train))
    steps = max(1, math.ceil(len(train) / batch))
    total = steps * args.epochs
    warmup = min(total // 2, max(steps, 50))
    base_lr = 0.01 * batch / 64
    decay, no_decay = [], []
    for n, p in model.named_parameters():
        (no_decay if p.ndim <= 1 else decay).append(p)
    opt = torch.optim.SGD([{"params": decay, "weight_decay": 5e-4}, {"params": no_decay, "weight_decay": 0}],
                          lr=base_lr, momentum=0.9, nesterov=True)
    scaler = torch.amp.GradScaler(enabled=device == "cuda")
    best, best_state, step = -1.0, None, 0
    for epoch in range(args.epochs):
        order = list(range(len(train)))
        random.shuffle(order)
        losses = []
        for s in range(steps):
            idx = order[s * batch:(s + 1) * batch] or order[:batch]
            imgs, targets = as_tensors([augment(*train[i]) for i in idx])
            lr = base_lr * (step + 1) / warmup if step < warmup else \
                base_lr * (0.05 + 0.95 * 0.5 * (1 + math.cos(math.pi * (step - warmup) / max(1, total - warmup))))
            for g in opt.param_groups:
                g["lr"] = lr
            with torch.autocast(device_type="cuda", enabled=device == "cuda"):
                out = model(imgs.to(device), targets.to(device))
            loss = out["total_loss"]
            opt.zero_grad()
            scaler.scale(loss).backward()
            scaler.step(opt)
            scaler.update()
            losses.append(float(loss))
            step += 1
        last = epoch == args.epochs - 1
        if last or (epoch + 1) % max(1, args.epochs // 10) == 0:
            score = ap50(model, val, len(classes), device)
            print("epoch %d/%d: loss %.3f, AP50 on the check pictures %.3f" % (epoch + 1, args.epochs, np.mean(losses), score))
            if score > best:
                best = score
                best_state = {k: v.detach().cpu().clone() for k, v in model.state_dict().items()}
        else:
            print("epoch %d/%d: loss %.3f" % (epoch + 1, args.epochs, np.mean(losses)))
    model.load_state_dict(best_state)

    with tempfile.TemporaryDirectory() as tmp:
        onnx_path = os.path.join(tmp, "detector.onnx")
        export(model, onnx_path)
        info = {
            "classes": classes,
            "trained_at": datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds"),
            "pictures": len(train) + len(val),
            "epochs": args.epochs,
            "map50": round(best, 4),
        }
        with zipfile.ZipFile(args.out, "w", zipfile.ZIP_DEFLATED) as zf:
            zf.write(onnx_path, "detector.onnx")
            zf.writestr("detector.json", json.dumps(info, indent=2) + "\n")
    print("wrote %s (AP50 %.3f). Install it in the app: Settings > System > Site detector > Install." % (args.out, best))


if __name__ == "__main__":
    main()
