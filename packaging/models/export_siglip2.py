"""Exports Google's SigLIP 2 (Apache License 2.0) to two small ONNX models
for the server's footage search: one turns a picture into an embedding,
the other turns words into one. Also writes the tokenizer, the settings the
server needs, and reference values its Go code is tested against.

    python export_siglip2.py OUT_DIR
"""

import json
import sys
from pathlib import Path

import numpy as np
import onnxruntime as ort
import torch
from onnxruntime.quantization import QuantType, quantize_dynamic
from transformers import AutoModel, AutoProcessor

MODEL = "google/siglip2-base-patch16-224"
TEXT_LEN = 64
PHRASES = ["red car", "a person with a backpack", "white van!", "man in a hi-vis vest", "forklift"]

out = Path(sys.argv[1])
out.mkdir(parents=True, exist_ok=True)
model = AutoModel.from_pretrained(MODEL).eval()
proc = AutoProcessor.from_pretrained(MODEL)
print(type(model).__name__, type(proc).__name__, type(proc.tokenizer).__name__)


class Vision(torch.nn.Module):
    def __init__(self, m):
        super().__init__()
        self.m = m

    def forward(self, pixel_values):
        e = self.m.get_image_features(pixel_values=pixel_values)
        return e / e.norm(dim=-1, keepdim=True)


class Text(torch.nn.Module):
    def __init__(self, m):
        super().__init__()
        self.m = m

    def forward(self, input_ids):
        e = self.m.get_text_features(input_ids=input_ids)
        return e / e.norm(dim=-1, keepdim=True)


size = proc.image_processor.size
side = size.get("height") or size.get("shortest_edge")
pix = torch.zeros(1, 3, side, side)
ids = torch.zeros(1, TEXT_LEN, dtype=torch.long)
for name, mod, arg, inp in [("vision", Vision(model), pix, "pixel_values"), ("text", Text(model), ids, "input_ids")]:
    f32 = out / f"siglip2-{name}-f32.onnx"
    torch.onnx.export(mod, (arg,), f32, input_names=[inp], output_names=["embedding"],
                      dynamic_axes={inp: {0: "batch"}, "embedding": {0: "batch"}}, opset_version=17, dynamo=False)
    quantize_dynamic(f32, out / f"siglip2-{name}.onnx", weight_type=QuantType.QInt8, per_channel=True,
                     op_types_to_quantize=["MatMul", "Gather"])
    (out / f"siglip2-{name}-f32.onnx").rename(out.parent / f"siglip2-{name}-f32.onnx")

proc.tokenizer.save_pretrained(out / "tok")
(out / "tok" / "tokenizer.json").rename(out / "siglip2-tokenizer.json")

# A fixed test picture, made the same way by the Go test: bands of colour.
img = np.zeros((side, side, 3), dtype=np.uint8)
for y in range(side):
    for x in range(side):
        img[y, x] = ((x * 3 + y * 5) % 256, (x * 7) % 256, (y * 2 + 60) % 256)
ip = proc.image_processor(images=[img], return_tensors="pt")
print("image processor", proc.image_processor)

tok = proc.tokenizer([p.lower() for p in PHRASES], padding="max_length", max_length=TEXT_LEN, truncation=True, return_tensors="pt")
with torch.no_grad():
    ref_img = Vision(model)(ip["pixel_values"]).numpy()
    ref_txt = Text(model)(tok["input_ids"]).numpy()
vs = ort.InferenceSession(str(out / "siglip2-vision.onnx"))
ts = ort.InferenceSession(str(out / "siglip2-text.onnx"))
q_img = vs.run(None, {"pixel_values": ip["pixel_values"].numpy()})[0]
q_txt = ts.run(None, {"input_ids": tok["input_ids"].numpy()})[0]
print("int8 vs float cosine: image", float((q_img * ref_img).sum()), "text", [float(v) for v in (q_txt * ref_txt).sum(-1)])

# The same on real photos, and whether captions still pick the right one.
from skimage import data as skdata
photos = {"astronaut": skdata.astronaut(), "coffee": skdata.coffee(), "cat": skdata.chelsea(), "rocket": skdata.rocket()}
captions = ["an astronaut", "a cup of coffee", "a cat", "a rocket", "a red car", "a person with a backpack"]
pp = proc.image_processor(images=list(photos.values()), return_tensors="pt")["pixel_values"]
ct = proc.tokenizer(captions, padding="max_length", max_length=TEXT_LEN, truncation=True, return_tensors="pt")["input_ids"]
with torch.no_grad():
    f_img = Vision(model)(pp).numpy()
    f_txt = Text(model)(ct).numpy()
fv = ort.InferenceSession(str(out.parent / "siglip2-vision-f32.onnx"))
i_img = vs.run(None, {"pixel_values": pp.numpy()})[0]
i_txt = ts.run(None, {"input_ids": ct.numpy()})[0]
print("photos int8 vs float cosine", [round(float(v), 4) for v in (i_img * f_img).sum(-1)])
print("captions int8 vs float cosine", [round(float(v), 4) for v in (i_txt * f_txt).sum(-1)])
for label, a, b in [("float", f_img, f_txt), ("int8", i_img, i_txt)]:
    sim = b @ a.T
    print(label, "best photo per caption", [list(photos)[k] for k in sim.argmax(1)], "probabilities", np.round(1 / (1 + np.exp(-(sim * float(model.logit_scale.exp()) + float(model.logit_bias)))), 3).tolist())
scale = float(model.logit_scale.exp())
bias = float(model.logit_bias)
sims = q_txt @ q_img.T
print("phrase similarity to test picture", sims.ravel().tolist())

info = {
    "model": MODEL,
    "licence": "Apache-2.0",
    "image_size": side,
    "image_mean": list(proc.image_processor.image_mean),
    "image_std": list(proc.image_processor.image_std),
    "resample": int(proc.image_processor.resample),
    "text_length": TEXT_LEN,
    "lowercase": True,
    "pad_id": proc.tokenizer.pad_token_id,
    "eos_id": proc.tokenizer.eos_token_id,
    "bos_id": proc.tokenizer.bos_token_id,
    "logit_scale": scale,
    "logit_bias": bias,
    "dim": int(q_img.shape[-1]),
}
(out / "siglip2-info.json").write_text(json.dumps(info, indent=1))
golden = {
    "phrases": PHRASES,
    "ids": tok["input_ids"].tolist(),
    "text_embedding_head": [r[:16].tolist() for r in q_txt],
    "image_embedding_head": q_img[0][:16].tolist(),
    "pixel_head": ip["pixel_values"][0, :, 0, :8].tolist(),
}
(out / "siglip2-golden.json").write_text(json.dumps(golden))
print(json.dumps(info, indent=1))
print("ids", tok["input_ids"][:, :12].tolist())
for f in sorted(out.iterdir()):
    print(f.name, f.stat().st_size if f.is_file() else "")
