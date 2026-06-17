package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// [학습 포인트: struct]
// Config는 앱 실행에 필요한 설정값을 하나의 데이터 구조로 묶은 구조체입니다.
// Go에서는 서로 다른 타입의 값을 하나로 묶을 때 struct를 사용합니다.
type Config struct {
	FilePath     string
	Port         int
	MaxLines     int
	MaxIncidents int
	MaxSizeMB    int64
	Keywords     []string
}

// [학습 포인트: Visibility Rule]
// Incident는 대문자로 시작하므로 외부 패키지에서도 접근 가능한 Exported 타입입니다.
// Time, Level, Source, Message 필드도 대문자로 시작하므로 JSON 인코딩 시 접근 가능합니다.
type Incident struct {
	Time    string `json:"time"`
	Level   string `json:"level"`
	Source  string `json:"source"`
	Message string `json:"message"`
}

// Store는 탐지된 Incident를 메모리에 보관하는 저장소 역할을 합니다.
type Store struct {
	// [학습 포인트: Mutex]
	// 여러 HTTP 요청이 동시에 Store를 읽거나 쓸 수 있으므로 sync.Mutex로 동시 접근을 보호합니다.
	mu        sync.Mutex
	incidents []Incident
	maxItems  int
}

// [학습 포인트: Pointer Return]
// *Store는 Store의 메모리 주소를 반환한다는 뜻입니다.
// 큰 구조체를 복사하지 않고 원본 저장소를 계속 사용하기 위해 포인터를 반환합니다.
func NewStore(maxItems int) *Store {
	return &Store{
		incidents: make([]Incident, 0),
		maxItems:  maxItems,
	}
}

// [학습 포인트: Receiver Function]
// func (s *Store) Add(...)는 Store 구조체에 연결된 메서드입니다.
// *Store 포인터 리시버를 사용하므로 함수 내부에서 원본 Store 상태를 변경할 수 있습니다.
func (s *Store) Add(incident Incident) {
	s.mu.Lock()

	// [학습 포인트: defer]
	// Lock을 잡은 뒤 바로 defer Unlock을 예약합니다.
	// 중간에 return이나 panic이 발생해도 함수 종료 시 Unlock이 실행되어 deadlock을 줄입니다.
	defer s.mu.Unlock()

	s.incidents = append(s.incidents, incident)

	if len(s.incidents) > s.maxItems {
		s.incidents = s.incidents[len(s.incidents)-s.maxItems:]
	}
}

func (s *Store) List() []Incident {
	s.mu.Lock()
	defer s.mu.Unlock()

	// [학습 포인트: Slice Copy]
	// 내부 slice를 그대로 반환하지 않고 복사본을 반환합니다.
	// 외부에서 Store 내부 데이터를 직접 수정하지 못하게 하기 위한 방어적 복사입니다.
	copied := make([]Incident, len(s.incidents))
	copy(copied, s.incidents)
	return copied
}

func (s *Store) Metrics() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()

	metrics := map[string]int{
		"total": 0,
		"WARN":  0,
		"ERROR": 0,
		"PANIC": 0,
		"FAIL":  0,
	}

	for _, incident := range s.incidents {
		metrics["total"]++
		metrics[incident.Level]++
	}

	return metrics
}

// [학습 포인트: package main / func main]
// package main과 func main은 실행 가능한 Go 프로그램의 시작점입니다.
func main() {
	cfg := parseFlags()

	// [학습 포인트: Error Handling]
	// Go는 try-catch 대신 함수가 error 값을 반환하고,
	// 호출한 쪽에서 if err != nil로 즉시 확인하는 방식을 사용합니다.
	if err := validateConfig(cfg); err != nil {
		log.Fatal("config error:", err)
	}

	store := NewStore(cfg.MaxIncidents)

	// [학습 포인트: Channel]
	// Incident 값을 고루틴 사이에서 안전하게 전달하기 위한 통로입니다.
	// 버퍼 크기 100을 두어 순간적으로 incident가 몰려도 약간의 여유를 둡니다.
	incidentChan := make(chan Incident, 100)

	// [학습 포인트: Goroutine]
	// go 키워드를 붙이면 collectIncidents 작업이 현재 main 흐름과 별도로 동시에 실행됩니다.
	go safeRun("collector", func() {
		collectIncidents(incidentChan, store)
	})

	if err := scanLogFile(cfg, incidentChan); err != nil {
		log.Fatal("scan error:", err)
	}

	startHTTPServer(cfg, store)
}

func parseFlags() Config {
	filePath := flag.String("file", "", "absolute path of log file")
	port := flag.Int("port", 8080, "http server port")
	maxLines := flag.Int("max-lines", 5000, "maximum lines to scan")
	maxIncidents := flag.Int("max-incidents", 100, "maximum incidents to keep in memory")
	maxSizeMB := flag.Int64("max-size-mb", 100, "maximum log file size in MB")
	keywords := flag.String("keywords", "warn,error,panic,fail,denied,refused,timeout", "comma separated keywords")

	flag.Parse()

	return Config{
		FilePath:     *filePath,
		Port:         *port,
		MaxLines:     *maxLines,
		MaxIncidents: *maxIncidents,
		MaxSizeMB:    *maxSizeMB,
		Keywords:     splitKeywords(*keywords),
	}
}

func validateConfig(cfg Config) error {
	if cfg.FilePath == "" {
		return fmt.Errorf("--file is required")
	}

	if !filepath.IsAbs(cfg.FilePath) {
		return fmt.Errorf("--file must be an absolute path")
	}

	info, err := os.Stat(cfg.FilePath)
	if err != nil {
		return err
	}

	if info.IsDir() {
		return fmt.Errorf("%s is a directory", cfg.FilePath)
	}

	sizeMB := info.Size() / 1024 / 1024
	if sizeMB > cfg.MaxSizeMB {
		return fmt.Errorf("file size %dMB exceeds max-size-mb %dMB", sizeMB, cfg.MaxSizeMB)
	}

	return nil
}

func splitKeywords(raw string) []string {
	parts := strings.Split(raw, ",")
	keywords := make([]string, 0, len(parts))

	for _, part := range parts {
		keyword := strings.TrimSpace(strings.ToLower(part))
		if keyword != "" {
			keywords = append(keywords, keyword)
		}
	}

	return keywords
}

func scanLogFile(cfg Config, out chan<- Incident) error {
	file, err := os.Open(cfg.FilePath)
	if err != nil {
		return err
	}

	// [학습 포인트: defer file.Close]
	// 파일을 성공적으로 연 뒤 바로 Close를 예약합니다.
	// 함수 중간에 에러가 나도 파일 디스크립터 누수를 방지할 수 있습니다.
	defer file.Close()

	scanner := bufio.NewScanner(file)
	lineCount := 0

	for scanner.Scan() {
		lineCount++
		if lineCount > cfg.MaxLines {
			break
		}

		line := scanner.Text()
		if incident, ok := parseIncident(line, cfg); ok {
			// [학습 포인트: Channel Send]
			// out <- incident는 채널로 Incident 값을 보내는 코드입니다.
			// 화살표 방향대로 데이터가 흐른다고 읽으면 됩니다.
			out <- incident
		}
	}

	if err := scanner.Err(); err != nil {
		return err
	}

	log.Printf("scan completed: file=%s scanned_lines=%d\n", cfg.FilePath, lineCount)
	return nil
}

// [학습 포인트: Unexported Function]
// parseIncident는 소문자로 시작하므로 현재 package 내부에서만 사용하는 private 성격의 함수입니다.
func parseIncident(line string, cfg Config) (Incident, bool) {
	lowerLine := strings.ToLower(line)

	for _, keyword := range cfg.Keywords {
		if strings.Contains(lowerLine, keyword) {
			level := normalizeLevel(keyword)

			return Incident{
				Time:    time.Now().Format(time.RFC3339),
				Level:   level,
				Source:  cfg.FilePath,
				Message: line,
			}, true
		}
	}

	return Incident{}, false
}

func normalizeLevel(keyword string) string {
	switch strings.ToLower(keyword) {
	case "warn", "warning":
		return "WARN"
	case "panic":
		return "PANIC"
	case "fail", "failed", "denied", "refused", "timeout":
		return "FAIL"
	default:
		return "ERROR"
	}
}

func collectIncidents(in <-chan Incident, store *Store) {
	for incident := range in {
		// [학습 포인트: Channel Receive]
		// for incident := range in 은 채널에서 Incident 값을 계속 받아 처리하는 패턴입니다.
		// 채널이 닫히면 반복문이 종료됩니다.
		store.Add(incident)
	}
}

func startHTTPServer(cfg Config, store *Store) {
	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "OK")
	})

	http.HandleFunc("/incidents", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if err := json.NewEncoder(w).Encode(store.List()); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	})

	http.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		metrics := store.Metrics()

		fmt.Fprintf(w, "log_incident_total %d\n", metrics["total"])
		fmt.Fprintf(w, "log_incident_warn_total %d\n", metrics["WARN"])
		fmt.Fprintf(w, "log_incident_error_total %d\n", metrics["ERROR"])
		fmt.Fprintf(w, "log_incident_panic_total %d\n", metrics["PANIC"])
		fmt.Fprintf(w, "log_incident_fail_total %d\n", metrics["FAIL"])
		fmt.Fprintf(w, "watched_file %q\n", cfg.FilePath)
	})

	addr := fmt.Sprintf(":%d", cfg.Port)
	log.Println("http server started on", addr)

	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatal("http server error:", err)
	}
}

func safeRun(name string, fn func()) {
	// [학습 포인트: panic / recover]
	// panic은 비정상 중단 신호이고, recover는 defer 함수 안에서 panic을 붙잡을 수 있습니다.
	// 백그라운드 goroutine에서 panic이 발생해도 전체 서버가 무너지지 않도록 방어합니다.
	defer func() {
		if r := recover(); r != nil {
			log.Printf("panic recovered in %s: %v\n", name, r)
		}
	}()

	fn()
}
