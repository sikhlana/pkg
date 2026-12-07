// Package redisbroadcast is a broadcast connector that carries frames between a service's replicas over Redis
// pub/sub, on channels named by a required prefix and the topic, so services sharing one Redis never read each other's
// messages. Its Module registers the connector as redis, for broadcast's mode to select.
package redisbroadcast
