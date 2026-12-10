# Changelog

## 1.0.1

Timestamp and Verify show clear confirmation states, labeled identifiers and readable UTC block times. The proof download is the primary action when the timestamp is safe.

## 1.0.0

BlockTSA version 1 uses deterministic SHA-512 Merkle batches and compact portable inclusion proofs. The browser and CLI verify the proof locally and check the committed root, timestamp and confirmation state against an independent RPC. The public explorer shows batch roots and their blockchain evidence. Service statistics include average leaves and inclusion path size alongside transaction fees.
