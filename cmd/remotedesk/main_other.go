//go:build !windows

package main

import "fmt"

func main() {
	fmt.Println("RemoteDesk 客户端目前仅支持 Windows 10/11 x64。")
}
