// Package faults is the vocabulary every store's faults share: a Category per failure that says whether and how a
// failed call can be retried, the sentinels for failures several stores report, and the interfaces a fault answers
// through. The store modules (postgres/postgresfaults, mysql/mysqlfaults, redis/redisfaults and amqp/amqpfaults)
// turn their driver's errors into faults; this package lets a caller classify and match those faults without
// importing any store's module.
package faults
