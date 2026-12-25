package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"log"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

// localIPv4s 返回本机全部局域网 IPv4（用于证书 SAN）
func localIPv4s() []net.IP {
	var out []net.IP
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipnet, ok := a.(*net.IPNet); ok {
				if ip4 := ipnet.IP.To4(); ip4 != nil {
					out = append(out, ip4)
				}
			}
		}
	}
	return out
}

// serverCertPEM 当前使用的证书 PEM（供 /cert 下载，方便手机安装信任）
var serverCertPEM []byte

// loadOrCreateTLS 加载或生成内置自签名证书（有效期 825 天，持久化到 data/）
// 自签名证书使浏览器可以 https 访问本服务，从而获得安全上下文、启用摄像头等能力。
// 桌面浏览器首次访问会提示"不安全"，点"高级 → 继续前往"信任一次即可；
// 手机可通过 https://<本机IP>:10002/cert 下载证书并安装为 CA 凭据。
func loadOrCreateTLS(dataDir string) (tls.Certificate, error) {
	certPath := filepath.Join(dataDir, "cert.pem")
	keyPath := filepath.Join(dataDir, "key.pem")

	// 尝试加载已存在的证书（仍可用则复用）
	if certPEM, err := os.ReadFile(certPath); err == nil {
		if keyPEM, err := os.ReadFile(keyPath); err == nil {
			if cert, err := tls.X509KeyPair(certPEM, keyPEM); err == nil {
				if certStillGood(cert) {
					serverCertPEM = certPEM
					log.Printf("  已加载证书: %s", certPath)
					return cert, nil
				}
				log.Printf("  证书即将到期或不匹配当前网络环境，将重新生成")
			}
		}
	}

	// 生成新证书
	cert, certPEM, keyPEM, err := generateSelfSignedCert()
	if err != nil {
		return tls.Certificate{}, err
	}
	_ = os.WriteFile(certPath, certPEM, 0644)
	_ = os.WriteFile(keyPath, keyPEM, 0600)
	serverCertPEM = certPEM
	return cert, nil
}

// certStillGood 检查已有证书是否仍然可用（未过期、未临近到期、可作为 CA 被手机安装、包含当前局域网 IP）
func certStillGood(cert tls.Certificate) bool {
	if len(cert.Certificate) == 0 {
		return false
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return false
	}
	// iOS/Android 要求手动安装为 CA 的证书具备 CA:TRUE，旧版本证书没有，需重建
	if !leaf.IsCA {
		return false
	}
	if time.Now().After(leaf.NotAfter) || time.Now().Before(leaf.NotBefore) {
		return false
	}
	if time.Until(leaf.NotAfter) < 30*24*time.Hour {
		return false
	}
	// 当前局域网 IP 必须都在 SAN 中（换网络后旧证书会不匹配）
	for _, ip := range localIPv4s() {
		found := false
		for _, sip := range leaf.IPAddresses {
			if sip.Equal(ip) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// generateSelfSignedCert 生成 ECDSA P-256 自签名证书
// SAN 覆盖 localhost、127.0.0.1、::1 及本机所有局域网 IP，方便手机/局域网 https 访问
func generateSelfSignedCert() (tls.Certificate, []byte, []byte, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, nil, err
	}

	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return tls.Certificate{}, nil, nil, err
	}

	now := time.Now()
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "WatermarkCam 水印相机",
			Organization: []string{"WatermarkCam"},
		},
		NotBefore: now.Add(-time.Hour),
		// iOS 13+ 拒绝有效期超过 825 天的服务器证书，取 825 天以兼容 iOS/Android
		NotAfter: now.AddDate(0, 0, 825),
		// 同时具备 CertSign + IsCA，手机/平板才能把本证书安装为受信任的 CA 凭据
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost", "watermarkcam.local"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}

	// 附加本机局域网 IPv4（手机同网段 https 访问时证书 IP 匹配，可减少告警）
	for _, ip := range localIPv4s() {
		tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
	}

	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, nil, nil, fmt.Errorf("生成证书失败: %w", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return tls.Certificate{}, nil, nil, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return tls.Certificate{}, nil, nil, err
	}
	log.Printf("  已生成自签名证书（有效期至 %s，可作为 CA 安装到手机）", tmpl.NotAfter.Format("2006-01-02"))
	return cert, certPEM, keyPEM, nil
}
