package main

import (
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Структура ответа от Open-Meteo (упрощённая)
type OpenMeteoResponse struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Timezone  string  `json:"timezone"`
	Current   struct {
		Temperature float64 `json:"temperature"`
		WindSpeed   float64 `json:"windspeed"`
		WeatherCode int     `json:"weathercode"`
		Time        string  `json:"time"`
	} `json:"current_weather"`
}

// Наш объект для шаблона
type WeatherData struct {
	City        string
	Latitude    float64
	Longitude   float64
	Temperature float64
	WindSpeed   float64
	WeatherCode int
	Time        string
	FromCache   bool
	Error       string
}

// Настройка города → координаты
var cityCoords = map[string]struct {
	Lat float64
	Lon float64
}{
	"amsterdam": {Lat: 52.3676, Lon: 4.9041},
	"rotterdam": {Lat: 51.9244, Lon: 4.4777},
	"moscow":    {Lat: 55.7558, Lon: 37.6173},
	"london":    {Lat: 51.5074, Lon: -0.1278},
	"paris":     {Lat: 48.8566, Lon: 2.3522},
}

// Элемент кэша
type cacheItem struct {
	Data      WeatherData
	ExpiresAt time.Time
}

// кэш
type WeatherCache struct {
	mu    sync.RWMutex
	store map[string]cacheItem
	ttl   time.Duration
}

func NewWeatherCache(ttl time.Duration) *WeatherCache {
	return &WeatherCache{
		store: make(map[string]cacheItem),
		ttl:   ttl,
	}
}

func (c *WeatherCache) Get(city string) (WeatherData, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	item, ok := c.store[city]
	if !ok {
		return WeatherData{}, false
	}
	if time.Now().After(item.ExpiresAt) {
		return WeatherData{}, false
	}
	return item.Data, true
}

func (c *WeatherCache) Set(city string, data WeatherData) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.store[city] = cacheItem{
		Data:      data,
		ExpiresAt: time.Now().Add(c.ttl),
	}
}

var (
	tmpl         *template.Template
	weatherCache *WeatherCache
)

func main() {
	// Инициализация шаблонов
	var err error
	tmpl, err = template.ParseFiles("templates/index.html")
	if err != nil {
		log.Fatalf("error parsing template: %v", err)
	}

	// Кэш на 5 минут
	weatherCache = NewWeatherCache(5 * time.Minute)

	http.HandleFunc("/", handleIndex)
	http.HandleFunc("/weather", handleWeather)

	log.Println("Server started on :8075")
	if err := http.ListenAndServe(":8075", nil); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

// Обработчик главной страницы
func handleIndex(w http.ResponseWriter, r *http.Request) {
	// Пустые данные – просто форма
	data := WeatherData{}
	if err := tmpl.Execute(w, data); err != nil {
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
}

// Обработчик запроса погоды
func handleWeather(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	city := r.FormValue("city")
	if city == "" {
		renderError(w, "Не указан город")
		return
	}

	coords, ok := cityCoords[city]
	if !ok {
		renderError(w, "Неизвестный город, выбери из списка")
		return
	}

	// Сначала пытаемся взять из кэша
	if cached, ok := weatherCache.Get(city); ok {
		cached.FromCache = true
		if err := tmpl.Execute(w, cached); err != nil {
			http.Error(w, "template error", http.StatusInternalServerError)
		}
		return
	}

	// Если в кэше нет — идём во внешнее API
	data, err := fetchWeather(coords.Lat, coords.Lon)
	if err != nil {
		renderError(w, "Ошибка при запросе к внешнему API: "+err.Error())
		return
	}
	data.City = city
	data.FromCache = false

	// Кладём в кэш
	weatherCache.Set(city, data)

	if err := tmpl.Execute(w, data); err != nil {
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
}

// Запрос к Open-Meteo
func fetchWeather(lat, lon float64) (WeatherData, error) {
	// Документация: https://open-meteo.com/
	url := "https://api.open-meteo.com/v1/forecast?latitude=" +
		strconv.FormatFloat(lat, 'f', 4, 64) +
		"&longitude=" +
		strconv.FormatFloat(lon, 'f', 4, 64) +
		"&current_weather=true"

	resp, err := http.Get(url)
	if err != nil {
		return WeatherData{}, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return WeatherData{}, err
	}

	var om OpenMeteoResponse
	if err := json.NewDecoder(resp.Body).Decode(&om); err != nil {
		return WeatherData{}, err
	}

	return WeatherData{
		Latitude:    om.Latitude,
		Longitude:   om.Longitude,
		Temperature: om.Current.Temperature,
		WindSpeed:   om.Current.WindSpeed,
		WeatherCode: om.Current.WeatherCode,
		Time:        om.Current.Time,
	}, nil
}

func renderError(w http.ResponseWriter, msg string) {
	data := WeatherData{
		Error: msg,
	}
	if err := tmpl.Execute(w, data); err != nil {
		http.Error(w, "template error", http.StatusInternalServerError)
		return
	}
}
