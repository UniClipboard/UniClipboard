package sqldb

// Preserve the previous ARM64 driver's WAL sync policy.
const WriteOptions = androidWriteOptions + "&_synchronous=FULL"
