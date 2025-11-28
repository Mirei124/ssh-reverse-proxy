package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"
)

type SSHForward struct {
	User             string
	ServerAddr       string
	PrivateKeyPath   string
	LocalForwardAddr string
	PrivateKeyPasswd string
}

func (p *SSHForward) loadPrivateKey() (ssh.Signer, error) {
	key, err := os.ReadFile(p.PrivateKeyPath)
	if err != nil {
		return nil, fmt.Errorf("read key: %v", err)
	}
	signer, err := ssh.ParsePrivateKey(key)
	if err != nil {
		fmt.Printf("parse key: %v", err)
	} else {
		return signer, nil
	}
	signer, err = ssh.ParsePrivateKeyWithPassphrase(key, []byte(p.PrivateKeyPasswd))
	if err != nil {
		return nil, fmt.Errorf("parse key: %v", err)
	}
	return signer, nil
}

func (p *SSHForward) startSSHConnect() (*ssh.Client, error) {
	signer, err := p.loadPrivateKey()
	if err != nil {
		return nil, fmt.Errorf("load key: %v", err)
	}
	auths := []ssh.AuthMethod{ssh.PublicKeys(signer)}
	clientConfig := &ssh.ClientConfig{
		User:            p.User,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Auth:            auths,
	}
	// clientConfig.HostKeyAlgorithms = append(clientConfig.HostKeyAlgorithms, ssh.KeyAlgoED25519)
	client, err := ssh.Dial("tcp", p.ServerAddr, clientConfig)
	if err != nil {
		return nil, fmt.Errorf("dial server: %v", err)
	}
	go keepAlive(client)
	return client, nil
}

func keepAlive(client *ssh.Client) {
	ticker := time.NewTicker(60 * time.Second)
	defer ticker.Stop()

	failCount := 0
	for range ticker.C {
		_, _, err := client.SendRequest("keepalive", true, nil)
		if err != nil {
			log.Printf("keepalive: %v", err)
			failCount++

			if failCount >= 3 {
				client.Close()
				return
			}
		} else {
			failCount = 0
		}
	}
}

func getRandomPort(client *ssh.Client) (int, error) {
	for port := 10000; port <= 10100; port++ {
		l, err := client.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			if port == 10100 {
				return 0, err
			}
			continue
		}
		defer l.Close()
		return port, nil
	}
	return 0, errors.New("listen random port failed")
}

func (p *SSHForward) setupReverseProxy(client *ssh.Client) error {
	port, err := getRandomPort(client)
	if err != nil {
		return fmt.Errorf("get random port: %v", err)
	}
	listener, err := client.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		return fmt.Errorf("reverse proxy: %v", err)
	}
	log.Printf("listening on %s", listener.Addr())
	log.Printf("forward %s:%d -> %s", strings.Split(p.ServerAddr, ":")[0], port, p.LocalForwardAddr)

	for {
		remoteConn, err := listener.Accept()
		if err != nil {
			return fmt.Errorf("remote connect: %v", err)
		}

		go func(remote net.Conn) {
			defer remote.Close()

			localConn, err := net.Dial("tcp", p.LocalForwardAddr)
			if err != nil {
				log.Printf("local dial: %v", err)
				return
			}
			defer localConn.Close()

			go io.Copy(localConn, remote)
			io.Copy(remote, localConn)
		}(remoteConn)
	}
}

func run(cmd *cobra.Command, args []string) {
	for {
		client, err := sshForward.startSSHConnect()
		if err != nil {
			log.Printf("connect: %v", err)
			time.Sleep(5 * time.Second)
			continue
		}

		log.Printf("connected %s", sshForward.ServerAddr)
		err = sshForward.setupReverseProxy(client)

		client.Close()
		log.Printf("forward stop: %v", err)
		time.Sleep(5 * time.Second)
		continue
	}
}

var sshForward SSHForward

func main() {

	rootCmd := &cobra.Command{Run: run}
	rootCmd.Flags().StringVarP(&sshForward.User, "user", "u", "admin", "转发服务器用户名")
	rootCmd.Flags().StringVarP(&sshForward.ServerAddr, "serveraddr", "s", "111.111.111.111:22", "转发服务器地址")
	rootCmd.Flags().StringVarP(&sshForward.PrivateKeyPath, "privatekeypath", "k", ".ssh/id_rsa", "ssh私钥路径")
	rootCmd.Flags().StringVarP(&sshForward.LocalForwardAddr, "localforwardaddr", "l", "127.0.0.1:22", "实例ssh地址")
	rootCmd.Flags().StringVarP(&sshForward.PrivateKeyPasswd, "privatekeypasswd", "p", "", "ssh私钥密码")

	if err := rootCmd.Execute(); err != nil {
		fmt.Printf("cli: %v", err)
	}
}
