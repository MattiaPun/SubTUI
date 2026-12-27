package api

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var httpClient = &http.Client{
	Timeout: 20 * time.Second,
}

// Helper: Generate a random salt
func generateSalt() string {
	b := make([]byte, 8)

	_, err := rand.Read(b)
	if err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}

	return hex.EncodeToString(b)
}

// Helper: Compose the needed parameters
func getAuthParams() url.Values {
	v := url.Values{}
	v.Set("v", "1.16.1")
	v.Set("c", "SubTUI")
	v.Set("f", "json")

	switch strings.ToLower(AppServerConfig.Server.AuthMethod) {
	case "plaintext":
		salt := generateSalt()
		hash := md5.Sum([]byte(AppServerConfig.Server.Password + salt))
		token := hex.EncodeToString(hash[:])
		v.Set("u", AppServerConfig.Server.Username)
		v.Set("t", token)
		v.Set("s", salt)

	case "hashed":
		v.Set("u", AppServerConfig.Server.Username)
		v.Set("t", AppServerConfig.Server.PasswordToken)
		v.Set("s", AppServerConfig.Server.PasswordSalt)

	case "api_key":
		v.Set("apiKey", AppServerConfig.Server.ApiKey)
	}

	return v
}

// Helper: Redact sensitive parameters for debug log
func redactURL(rawUrl string) string {
	if !AppServerConfig.Security.RedactCredentialsInLogs {
		return rawUrl
	}

	parsed, err := url.Parse(rawUrl)
	if err != nil {
		return "<redacted_url>"
	}

	q := parsed.Query()
	if _, ok := q["t"]; ok {
		q.Set("t", "<REDACTED>")
	}
	if _, ok := q["s"]; ok {
		q.Set("s", "<REDACTED>")
	}
	if _, ok := q["p"]; ok {
		q.Set("p", "<REDACTED>")
	}
	if _, ok := q["apiKey"]; ok {
		q.Set("apiKey", "<REDACTED>")
	}

	parsed.RawQuery = q.Encode()
	return parsed.String()
}

// Helper: Redact the URL that *url.Error includes in its message
func redactError(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		urlErr.URL = redactURL(urlErr.URL)
	}

	return err
}

func subsonicGET(endpoint string, params url.Values) (*SubsonicResponse, error) {
	baseUrl := AppServerConfig.Server.URL + "/rest" + endpoint

	v := getAuthParams()

	for key, values := range params {
		for _, value := range values {
			v.Add(key, value)
		}
	}

	fullUrl := baseUrl + "?" + v.Encode()

	log.Printf("[API] Request: %s", redactURL(fullUrl))
	resp, err := httpClient.Get(fullUrl)
	if err != nil {
		err = redactError(err)
		log.Printf("[API] Connection Failed: %v", err)
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	return decodeResponse(resp, redactURL(fullUrl))
}

// subsonicPOST sends the parameters in the body, as a queue can be too long for
// a URL.
func subsonicPOST(endpoint string, params url.Values) (*SubsonicResponse, error) {
	resp, err := postForm(context.Background(), httpClient, endpoint, params)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	return decodeResponse(resp, endpoint)
}

func postForm(ctx context.Context, client *http.Client, endpoint string, params url.Values) (*http.Response, error) {
	form := getAuthParams()
	for key, values := range params {
		form[key] = values
	}

	fullUrl := AppServerConfig.Server.URL + "/rest" + endpoint
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fullUrl, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, redactError(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	log.Printf("[API] Request: POST %s", redactURL(fullUrl))
	resp, err := client.Do(req)
	if err != nil {
		err = redactError(err)
		log.Printf("[API] Connection Failed: %v", err)
		return nil, err
	}

	return resp, nil
}

func decodeResponse(resp *http.Response, loggedUrl string) (*SubsonicResponse, error) {
	if resp.StatusCode != http.StatusOK {
		log.Printf("[API] HTTP Error: %d | URL: %s", resp.StatusCode, loggedUrl)
		return nil, fmt.Errorf("server error (HTTP %d)", resp.StatusCode)
	}

	var result SubsonicResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}

	return &result, nil
}

func SubsonicLoginCheck() error {
	params := url.Values{
		"username": {AppServerConfig.Server.Username},
	}

	data, err := subsonicGET("/getUser", params)
	if err != nil {
		return fmt.Errorf("network error: %v", err)
	}

	if data.Response.Status == "failed" && data.Response.Error != nil {
		if data.Response.Error.Code == 40 {
			return fmt.Errorf("invalid credentials")
		}
		return fmt.Errorf("api error: %s", data.Response.Error.Message)
	}

	if data.Response.User == nil && data.Response.Status == "ok" {
		return nil
	}

	return nil
}

func SubsonicSearchArtist(query string, offset int) ([]Artist, error) {
	params := url.Values{
		"query":        {query},
		"artistCount":  {"150"},
		"artistOffset": {strconv.Itoa(offset)},
		"albumCount":   {"0"},
		"albumOffset":  {"0"},
		"songCount":    {"0"},
		"songOffset":   {"0"},
	}

	data, err := subsonicGET("/search3", params)
	if err != nil {
		return nil, err
	}

	return data.Response.SearchResult.Artists, nil
}

func SubsonicSearchAlbum(query string, offset int) ([]Album, error) {
	params := url.Values{
		"query":        {query},
		"artistCount":  {"0"},
		"artistOffset": {"0"},
		"albumCount":   {"150"},
		"albumOffset":  {strconv.Itoa(offset)},
		"songCount":    {"0"},
		"songOffset":   {"0"},
	}

	data, err := subsonicGET("/search3", params)
	if err != nil {
		return nil, err
	}

	return data.Response.SearchResult.Albums, nil
}

func SubsonicSearchSong(query string, offset int) ([]Song, error) {
	params := url.Values{
		"query":        {query},
		"artistCount":  {"0"},
		"artistOffset": {"0"},
		"albumCount":   {"0"},
		"albumOffset":  {"0"},
		"songCount":    {"150"},
		"songOffset":   {strconv.Itoa(offset)},
	}

	data, err := subsonicGET("/search3", params)
	if err != nil {
		return nil, err
	}

	return data.Response.SearchResult.Songs, nil
}

func SubsonicGetPlaylistSongs(id string) ([]Song, error) {
	params := url.Values{
		"id": {id},
	}

	data, err := subsonicGET("/getPlaylist", params)
	if err != nil {
		return nil, err
	}

	return data.Response.PlaylistDetail.Entries, nil
}

func SubsonicGetPlaylists() ([]Playlist, error) {
	params := url.Values{}

	data, err := subsonicGET("/getPlaylists", params)
	if err != nil {
		return nil, err
	}

	return data.Response.PlaylistContainer.Playlists, nil
}

func SubsonicGetAlbum(id string) ([]Song, error) {
	params := url.Values{
		"id": {id},
	}

	data, err := subsonicGET("/getAlbum", params)
	if err != nil {
		return nil, err
	}

	return data.Response.Album.Songs, nil
}

func SubsonicGetAlbumList(searchType string, offset int) ([]Album, error) {
	params := url.Values{
		"type":   {searchType},
		"size":   {"150"},
		"offset": {strconv.Itoa(offset)},
	}

	data, err := subsonicGET("/getAlbumList", params)
	if err != nil {
		return nil, err
	}

	return data.Response.AlbumList.Albums, nil
}

func SubsonicGetArtist(id string) ([]Album, error) {
	params := url.Values{
		"id": {id},
	}

	data, err := subsonicGET("/getArtist", params)
	if err != nil {
		return nil, err
	}

	return data.Response.Artist.Albums, nil
}

func SubsonicStar(ids []string) {
	params := url.Values{}
	for _, id := range ids {
		params.Add("id", id)
	}

	_, _ = subsonicGET("/star", params)
}

func SubsonicUnstar(ids []string) {
	params := url.Values{}
	for _, id := range ids {
		params.Add("id", id)
	}

	_, _ = subsonicGET("/unstar", params)
}

func SubsonicGetStarred() (*SearchResult3, error) {
	data, err := subsonicGET("/getStarred2", nil)
	if err != nil {
		return nil, err
	}

	return &SearchResult3{
		Artists: data.Response.Starred2.Artist,
		Albums:  data.Response.Starred2.Album,
		Songs:   data.Response.Starred2.Song,
	}, nil
}

func SubsonicRate(ID string, rating int) {
	params := url.Values{
		"id":     {ID},
		"rating": {strconv.Itoa(rating)},
	}

	_, _ = subsonicGET("/setRating", params)
}

func SubsonicStream(id string) string {
	baseUrl := AppServerConfig.Server.URL + "/rest/stream"

	v := getAuthParams()

	v.Set("id", id)
	v.Set("maxBitRate", "0")

	fullUrl := baseUrl + "?" + v.Encode()

	return fullUrl
}

func SubsonicScrobble(id string, submission bool) {
	time := strconv.FormatInt(time.Now().UTC().UnixMilli(), 10)

	params := url.Values{
		"id":         {id},
		"time":       {time},
		"submission": {strconv.FormatBool(submission)},
	}

	_, _ = subsonicGET("/scrobble", params)
}

func SubsonicCoverArtUrl(id string, size int) string {
	baseUrl := AppServerConfig.Server.URL + "/rest/getCoverArt"

	v := getAuthParams()

	v.Set("id", id)
	v.Set("size", strconv.Itoa(size))

	url := baseUrl + "?" + v.Encode()
	return url
}

func SubsonicCoverArt(id string, size int) ([]byte, error) {
	url := SubsonicCoverArtUrl(id, size)

	log.Printf("[API] Request: %s", redactURL(url))
	resp, err := httpClient.Get(url)
	if err != nil {
		err = redactError(err)
		log.Printf("[API] Failed to get cover Art: %v", err)
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	return data, nil
}

func SubsonicSaveQueue(ids []string, currentID string) {
	params := url.Values{
		"current": {currentID},
	}

	for _, id := range ids {
		params.Add("id", id)
	}

	_, _ = subsonicGET("/savePlayQueue", params)
}

func SubsonicGetQueue() (*PlayQueue, error) {
	params := url.Values{}

	data, err := subsonicGET("/getPlayQueue", params)
	if err != nil {
		return nil, err
	}

	return &data.Response.PlayQueue, nil
}

func SubsonicAddToPlaylist(playlistID string, songIds []string) {
	params := url.Values{
		"playlistId": {playlistID},
	}

	for _, id := range songIds {
		params.Add("songIdToAdd", id)
	}

	_, _ = subsonicGET("/updatePlaylist", params)
}

func SubsonicCreateShare(ids []string) (string, error) {
	params := url.Values{}

	for _, id := range ids {
		params.Add("id", id)
	}

	data, err := subsonicGET("/createShare", params)
	if err != nil {
		log.Printf("[ERROR] API Error in CreateShare: %s", err)
	}

	return data.Response.Shares.ShareList[0].URL, nil

}

func SubsonicGetSimilarSongs(id string) ([]Song, error) {
	params := url.Values{
		"id":    {id},
		"count": {"50"},
	}

	data, err := subsonicGET("/getSimilarSongs2", params)
	if err != nil {
		return nil, err
	}

	return data.Response.SimilarSongs.Songs, nil
}

func SubsonicGetLyrics(ID string) ([]StructuredLyrics, error) {
	params := url.Values{
		"id": {ID},
	}

	data, err := subsonicGET("/getLyricsBySongId", params)
	if err != nil {
		log.Printf("[ERROR] API Error in GetLyrics: %s", err)
		return nil, err
	}

	return data.Response.LyricsList.StructuredLyrics, nil
}
