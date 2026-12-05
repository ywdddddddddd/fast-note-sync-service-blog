package dao

// contentChangedOr returns the stored content-change time, falling back to mtime.
//
// The column is newer than most of the rows. A row written before it existed carries 0, and for
// that row mtime is the only evidence there is of when the text last changed — so a zero is read
// as "use mtime" rather than as "never changed". Every row written after the column exists carries
// its own value, which is why this fallback cannot mask a real answer.
//
// contentChangedOr 返回存下的内容变化时间，缺失时回退到 mtime。
//
// 这一列比大多数行都新。在它存在之前写入的行带 0，而对那一行来说，mtime 就是「正文最后什么时候变过」的
// 唯一证据——所以 0 读作「用 mtime」，而不是「从未变过」。
// 这一列存在之后写入的每一行都有自己的值，因此这个回退不可能盖住一个真实的答案。
func contentChangedOr(changedAt, mtime int64) int64 {
	if changedAt > 0 {
		return changedAt
	}
	return mtime
}
