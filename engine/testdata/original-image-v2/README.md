# Original image v2 end-to-end fixtures

These are synthetic 64 × 64 images. They contain no user content.

| File | Description | SHA-256 |
| --- | --- | --- |
| `animation.gif` | Two-frame GIF89a | `5dcd8ff1b5f50b22e905997e06e8495175b529e8ffc8f5ddea5823b4922cd193` |
| `animation.webp` | Two-frame WebP | `3bc4e476bd7fc7a376b41e631c8123864b2bd0f422dbad91ea78db115256d50e` |
| `still.heic` | HEVC image with the `heic` brand | `e8e6957ff26a95f03f6b691358cf126658a9e907901c73bab5fd690f0b9a2296` |
| `still.heif` | The same HEVC image with generic `mif1` brands | `4ab29d3bba5b9d57071be43cf83f0cc836caef29ba4519ea8bc5db52cdd10178` |

The source PNG is a generated red-to-blue gradient. ImageMagick 7 produced the
two animated images. `heif-enc` 1.19.5 produced the HEIC image. The HEIF fixture
replaces the major and compatible `heic` brands in the first `ftyp` box with
`mif1`; `heif-info` 1.19.5 identifies it as `image/heif` and reports a 64 × 64
primary image. The image payload and all boxes after `ftyp` are unchanged.
