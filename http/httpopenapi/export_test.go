package httpopenapi

// FailEncoding makes d fail to encode its document with err, standing in for a bug no route can cause.
func FailEncoding(d *Document, err error) {
	d.encode = func(any) ([]byte, error) { return nil, err }
}
