/**
 * [INPUT]: crypto/rand
 * [OUTPUT]: 提供随机字节
 * [POS]: 为握手密钥提供随机源
 * [PROTOCOL]: Update this header on change, then check AGENTS.md
 */
package engine

import "crypto/rand"

func crandRead(p []byte) (int, error) {
	return rand.Read(p)
}
