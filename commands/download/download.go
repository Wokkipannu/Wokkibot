package download

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"wokkibot/cookies"
	"wokkibot/utils"
	"wokkibot/wokkibot"

	"github.com/disgoorg/disgo/discord"
	"github.com/disgoorg/disgo/handler"
)

var DownloadCommand = discord.SlashCommandCreate{
	Name:        "download",
	Description: "Download a video",
	Options: []discord.ApplicationCommandOption{
		discord.ApplicationCommandOptionString{
			Name:        "url",
			Description: "The URL of the video",
			Required:    true,
		},
		discord.ApplicationCommandOptionString{
			Name:        "resolution",
			Description: "Overwrite the default 720p resolution in format sort",
			Required:    false,
			Choices: []discord.ApplicationCommandOptionChoiceString{
				{
					Name:  "1080p",
					Value: "1080",
				},
				{
					Name:  "720p",
					Value: "720",
				},
				{
					Name:  "480p",
					Value: "480",
				},
				{
					Name:  "360p",
					Value: "360",
				},
				{
					Name:  "240p",
					Value: "240",
				},
				{
					Name:  "144p",
					Value: "144",
				},
			},
		},
		discord.ApplicationCommandOptionString{
			Name:        "start",
			Description: "The time to start the video from (e.g. 1:30 or 90)",
			Required:    false,
		},
		discord.ApplicationCommandOptionString{
			Name:        "end",
			Description: "The time to end the video at (e.g. 2:45 or 165)",
			Required:    false,
		},
	},
}

type DownloadTask struct {
	e                 *handler.CommandEvent
	url               string
	filePathProcessed string
	tempDir           string
	maxFileSize       int
	guildMaxFileSize  int
	uploadAPIKey      string
	resolution        string
	from              string
	to                string
}

type DownloadProgress struct {
	ProgressPercentage string `json:"progress_percentage"`
}

const (
	downloadTimeout        = 3 * time.Minute
	conversionTimeout      = 5 * time.Minute
	mediaProbeTimeout      = 15 * time.Second
	updateInterval         = 1 * time.Second
	defaultBitrate         = "1M"
	defaultResolution      = "720"
	uploadServiceMaxSizeMB = 100
	pepoLandURL            = "https://pepo.land/"
	noDataBlocksError      = "ERROR: Did not get any data blocks" // In some cases yt-dlp will not get any data blocks and will return this error
)

var (
	taskQueue = make(chan DownloadTask, 10)
	once      sync.Once

	timeParamRegex    = regexp.MustCompile(`^(?:\d+(?:\.\d+)?|\d+:\d+(?:\.\d+)?|\d+:\d+:\d+(?:\.\d+)?)$`)
	fragmentFileRegex = regexp.MustCompile(`\.f\d+\.`)

	allowedSchemes = map[string]bool{
		"http":  true,
		"https": true,
	}

	shellDangerousChars = []string{";", "|", "$", "`", "\"", "'", "\\", "\n", "\r", "\t"}

	timeDangerousChars = []string{";", "|", "&", "$", "`", "$(", ")", "(", "\"", "'", "\\", "\n", "\r", "\t"}
	// Experimental: Disable all conversion and send original formats as Discord added more support for video formats
	conversionEnabled = false
)

func HandleDownload(b *wokkibot.Wokkibot) handler.CommandHandler {
	once.Do(func() {
		go downloadWorker()
	})

	return func(e *handler.CommandEvent) error {
		url := e.SlashCommandInteractionData().String("url")
		startTime := e.SlashCommandInteractionData().String("start")
		endTime := e.SlashCommandInteractionData().String("end")

		if err := utils.ValidateURL(url, allowedSchemes, shellDangerousChars); err != nil {
			utils.HandleError(e, "Invalid URL format", err.Error())
			return err
		}

		if err := utils.ValidateTimeParameter(startTime, timeParamRegex, timeDangerousChars); err != nil {
			utils.HandleError(e, "Invalid start time", err.Error())
			return err
		}

		if err := utils.ValidateTimeParameter(endTime, timeParamRegex, timeDangerousChars); err != nil {
			utils.HandleError(e, "Invalid end time", err.Error())
			return err
		}

		if err := e.Respond(discord.InteractionResponseTypeDeferredCreateMessage, nil); err != nil {
			return err
		}

		if err := os.MkdirAll("downloads", 0755); err != nil {
			return err
		}
		tempDir, err := os.MkdirTemp("downloads", "video_*")
		if err != nil {
			return err
		}

		guild, _ := e.Guild()

		newUrl, _ := handleSpecialScenarios(e, url)
		if newUrl != url {
			url = newUrl
		}

		var res string
		if e.SlashCommandInteractionData().String("resolution") != "" {
			res = e.SlashCommandInteractionData().String("resolution")
		} else {
			res = defaultResolution
		}

		guildMaxFileSize := utils.CalculateMaximumFileSizeForGuild(guild.Guild)
		maxFileSize := guildMaxFileSize
		if b.Config.UploadAPIKey != "" {
			maxFileSize = uploadServiceMaxSizeMB
		}

		task := DownloadTask{
			e:                 e,
			url:               url,
			filePathProcessed: filepath.Join(tempDir, fmt.Sprintf("%s_processed.mp4", utils.GenerateRandomName(10))),
			tempDir:           tempDir,
			maxFileSize:       maxFileSize,
			guildMaxFileSize:  guildMaxFileSize,
			uploadAPIKey:      b.Config.UploadAPIKey,
			resolution:        res,
			from:              startTime,
			to:                endTime,
		}
		taskQueue <- task

		_, err = e.UpdateInteractionResponse(discord.NewMessageUpdate().
			WithContent("Waiting for previous download tasks to finish..."))
		return err
	}
}

func downloadWorker() {
	for task := range taskQueue {
		handleDownloadAndConversion(task)
	}
}

func handleDownloadAndConversion(task DownloadTask) {
	e := task.e

	defer cleanup(task.tempDir)

	e.UpdateInteractionResponse(discord.NewMessageUpdate().
		WithContent("Starting video download..."))

	var downloadedFile string
	var err error

	if strings.HasPrefix(task.url, "https://i.ylilauta.org/") {
		downloadedFile, err = downloadFileWithCurl(task, e)
	} else {
		downloadedFile, err = downloadFile(task, e)
	}

	if err != nil {
		utils.HandleError(e, "Error while downloading video", err.Error())
		return
	}

	var processedFile string
	if conversionEnabled {
		processedFile, err = convertVideo(task, e, downloadedFile)
		if err != nil {
			utils.HandleError(e, "Error while converting video", err.Error())
			return
		}
	} else {
		processedFile = downloadedFile
	}

	fileSizeMB, err := getFileSizeMB(processedFile)
	if err != nil {
		utils.HandleError(e, "Error checking file size", err.Error())
		return
	}

	if fileSizeMB <= float64(task.guildMaxFileSize) {
		if err := attachFile(e, processedFile); err != nil {
			utils.HandleError(e, "Error while attaching file", err.Error())
			return
		}
		return
	}

	if task.uploadAPIKey == "" {
		utils.HandleError(e, "File too large", fmt.Sprintf("File is %.1fMB but the guild limit is %dMB and no upload service is configured", fileSizeMB, task.guildMaxFileSize))
		return
	}

	if fileSizeMB > uploadServiceMaxSizeMB {
		utils.HandleError(e, "File too large", fmt.Sprintf("File is %.1fMB which exceeds the %dMB upload service limit", fileSizeMB, uploadServiceMaxSizeMB))
		return
	}

	e.UpdateInteractionResponse(discord.NewMessageUpdate().
		WithContent("File size is higher than guild upload limit, uploading to pepo.land..."))

	expiryHours := calculateExpiryHours(fileSizeMB)

	uploadURL, err := uploadToPepoLand(processedFile, task.uploadAPIKey, expiryHours)
	if err != nil {
		utils.HandleError(e, "Error uploading file", err.Error())
		return
	}

	expiryDays := expiryHours / 24
	_, err = e.UpdateInteractionResponse(discord.NewMessageUpdate().
		WithContent(fmt.Sprintf("%s\nExpires in %d days.", uploadURL, expiryDays)))
	if err != nil {
		utils.HandleError(e, "Error updating message", err.Error())
		return
	}

	utils.UpdateStatistics("video_downloads")
}

func downloadFile(task DownloadTask, e *handler.CommandEvent) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), downloadTimeout)
	defer cancel()

	from := task.from
	to := task.to

	output := filepath.Join(task.tempDir, "video_download.%(ext)s")
	cmd := exec.CommandContext(ctx, "yt-dlp",
		task.url,
		"-o", output,
		"--max-filesize", fmt.Sprintf("%dM", task.maxFileSize),
		"--format-sort", fmt.Sprintf("res:%s,codec:h264", task.resolution),
		"--merge-output-format", "mp4",
		"--progress-template", "{\"progress_percentage\": \"%(progress._percent_str)s\"}",
		"--no-playlist",
		"--newline",
	)

	cookiesPath := filepath.Join(task.tempDir, "cookies.txt")
	if ok, err := cookies.WriteMerged(cookiesPath); err != nil {
		slog.Error("Error preparing yt-dlp cookies", "error", err)
	} else if ok {
		cmd.Args = append(cmd.Args, "--cookies", cookiesPath)
	}

	if from != "" {
		toValue := "inf"
		if to != "" {
			toValue = to
		}
		sectionArg := fmt.Sprintf("*%s-%s", from, toValue)
		cmd.Args = append(cmd.Args, "--download-sections", sectionArg)
	}

	return executeOperation(e, task, cmd, ctx, "download", "")
}

func downloadFileWithCurl(task DownloadTask, e *handler.CommandEvent) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), downloadTimeout)
	defer cancel()

	// We force mp4 here because special scenario URLs are normalized to end with "-apple.mp4"
	output := filepath.Join(task.tempDir, "video_download.mp4")

	cmd := exec.CommandContext(ctx, "curl",
		"-L",
		"-f",
		"-#",
		"-o", output,
		"--max-filesize", fmt.Sprintf("%d", task.maxFileSize*1024*1024),
		task.url,
	)

	return executeOperation(e, task, cmd, ctx, "curldownload", "")
}

func convertVideo(task DownloadTask, e *handler.CommandEvent, downloadedFile string) (string, error) {
	codec, err := getCodec(downloadedFile)
	if err != nil {
		return "", err
	}

	if codec == "h264" {
		return downloadedFile, nil
	}

	if codec == "mp3" {
		return downloadedFile, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), conversionTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-i", downloadedFile,
		"-c:v", "h264",
		"-b:v", defaultBitrate,
		"-c:a", "aac",
		"-pix_fmt", "yuv420p",
		"-f", "mp4",
		task.filePathProcessed,
		"-progress", "pipe:1",
		"-nostats",
	)

	return executeOperation(e, task, cmd, ctx, "conversion", downloadedFile)
}

func executeOperation(e *handler.CommandEvent, task DownloadTask, cmd *exec.Cmd, ctx context.Context, operation string, downloadedFile string) (string, error) {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", fmt.Errorf("error getting stdout: %w", err)
	}

	stderr := &bytes.Buffer{}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("error starting command: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	lastUpdate := time.Now()
	var lastPercentage float64

	e.UpdateInteractionResponse(discord.NewMessageUpdate().
		WithContent(fmt.Sprintf("Starting video %s\n%s %.2f%%", operation, createProgressBar(0.0), 0.0)))

	for scanner.Scan() {
		if operation == "download" {
			if strings.Contains(scanner.Text(), "File is larger than max-filesize") {
				_ = cmd.Process.Kill()
				return "", fmt.Errorf("file size exceeds the maximum allowed size of %dMB", task.maxFileSize)
			}

			if !strings.HasPrefix(scanner.Text(), "{") || !json.Valid([]byte(scanner.Text())) {
				continue
			}

			var progress DownloadProgress
			if err := json.Unmarshal([]byte(scanner.Text()), &progress); err != nil {
				continue
			}

			percentage, _ := strconv.ParseFloat(strings.TrimSuffix(progress.ProgressPercentage, "%"), 64)
			if time.Since(lastUpdate) >= updateInterval && percentage != lastPercentage {
				progress := createProgressBar(percentage)

				e.UpdateInteractionResponse(discord.NewMessageUpdate().
					WithContent(fmt.Sprintf("Downloading video\n%s %.2f%%", progress, percentage)))

				lastUpdate = time.Now()
				lastPercentage = percentage
			}
		}

		if operation == "conversion" {
			totalDuration, _ := getVideoDuration(downloadedFile)

			line := scanner.Text()

			if strings.Contains(line, "out_time=") {
				timeIndex := strings.Index(line, "out_time=")
				if timeIndex != -1 {
					currentTime := line[timeIndex+9:]

					var progressTime float64
					parts := strings.Split(currentTime, ":")
					if len(parts) == 3 {
						hours, _ := strconv.ParseFloat(parts[0], 64)
						minutes, _ := strconv.ParseFloat(parts[1], 64)
						seconds, _ := strconv.ParseFloat(parts[2], 64)
						progressTime = hours*3600 + minutes*60 + seconds
					}

					if totalDuration > 0 {
						progressPercentage := (progressTime / totalDuration) * 100
						if time.Since(lastUpdate) >= 1*time.Second && progressPercentage != lastPercentage {
							progress := createProgressBar(progressPercentage)
							e.UpdateInteractionResponse(discord.NewMessageUpdate().
								WithContent(fmt.Sprintf("Converting video\n%s %.2f%%", progress, progressPercentage)))
							lastUpdate = time.Now()
							lastPercentage = progressPercentage
						}
					}
				}
			}
		}

		if operation == "curldownload" {
			line := scanner.Text()
			if strings.HasPrefix(line, "###") {
				percentage := math.Min(float64(strings.Count(line, "#"))*2, 100.0)

				if time.Since(lastUpdate) >= updateInterval && percentage != lastPercentage {
					progress := createProgressBar(percentage)
					e.UpdateInteractionResponse(discord.NewMessageUpdate().
						WithContent(fmt.Sprintf("Downloading video\n%s %.2f%%", progress, percentage)))
					lastUpdate = time.Now()
					lastPercentage = percentage
				}
			}
		}
	}

	if err := cmd.Wait(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			utils.HandleError(e, "Timed out", fmt.Sprintf("%s canceled as it took too long", utils.CapitalizeFirstLetter(operation)))
			return "", fmt.Errorf("operation timed out")
		}
		errMsg := stderr.String()
		if errMsg == "" {
			errMsg = err.Error()
		}

		if operation == "download" && strings.Contains(errMsg, noDataBlocksError) {
			recoveredFile, recoveryErr := findDownloadedFile(task.tempDir)
			if recoveryErr == nil {
				if validateMediaFile(recoveredFile) == nil {
					slog.Warn("Recovering yt-dlp download despite no data blocks error",
						"file", recoveredFile,
						"error", errMsg,
					)
					return recoveredFile, nil
				}
			}
		}

		return "", fmt.Errorf("%s failed: %s", operation, errMsg)
	}

	if operation == "download" || operation == "curldownload" {
		return findDownloadedFile(task.tempDir)
	}

	return task.filePathProcessed, nil
}

func findDownloadedFile(tempDir string) (string, error) {
	files, err := filepath.Glob(filepath.Join(tempDir, "video_download.*"))
	if err != nil {
		return "", fmt.Errorf("error finding downloaded file: %w", err)
	}

	var selected string
	var selectedSize int64
	for _, file := range files {
		base := filepath.Base(file)
		if strings.HasSuffix(base, ".part") || strings.HasSuffix(base, ".ytdl") || fragmentFileRegex.MatchString(base) {
			continue
		}

		info, err := os.Stat(file)
		if err != nil {
			continue
		}

		if info.Size() > selectedSize {
			selected = file
			selectedSize = info.Size()
		}
	}

	if selected == "" {
		return "", fmt.Errorf("download did not output any files")
	}

	return selected, nil
}

func validateMediaFile(file string) error {
	info, err := os.Stat(file)
	if err != nil {
		return fmt.Errorf("error getting file info: %w", err)
	}
	if info.Size() == 0 {
		return fmt.Errorf("downloaded file is empty")
	}

	ctx, cancel := context.WithTimeout(context.Background(), mediaProbeTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "ffprobe",
		"-v", "error",
		"-show_entries", "format=format_name,duration",
		"-of", "default=noprint_wrappers=1",
		file,
	)
	output, err := cmd.CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("media probe timed out")
	}
	if err != nil {
		return fmt.Errorf("media probe failed: %w, output: %s", err, string(output))
	}
	if strings.TrimSpace(string(output)) == "" {
		return fmt.Errorf("media probe did not return metadata")
	}

	return nil
}

func getCodec(file string) (string, error) {
	cmd := exec.Command("ffprobe",
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=codec_name",
		"-of", "default=noprint_wrappers=1:nokey=1",
		file,
	)

	output, err := cmd.CombinedOutput()
	if err == nil && strings.TrimSpace(string(output)) != "" {
		return strings.TrimSpace(string(output)), nil
	}

	cmd = exec.Command("ffprobe",
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=codec_name",
		"-of", "default=noprint_wrappers=1:nokey=1",
		file,
	)

	output, err = cmd.CombinedOutput()
	if err != nil {
		slog.Error("Error running ffprobe",
			"error", err,
			"output", string(output),
			"file", file,
		)
		return "", fmt.Errorf("ffprobe error: %w, output: %s", err, string(output))
	}

	return strings.TrimSpace(string(output)), nil
}

func createProgressBar(percentage float64) string {
	filledBlocks := int(percentage / 100 * float64(20))

	bar := strings.Repeat("█", filledBlocks) + strings.Repeat("░", 20-filledBlocks)

	return bar
}

func cleanup(tempDir string) {
	if err := os.RemoveAll(tempDir); err != nil {
		fmt.Printf("Error while removing downloaded files: %v", err)
	}
}

func getVideoDuration(videoFile string) (float64, error) {
	cmd := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "default=noprint_wrappers=1:nokey=1", videoFile)

	durationOutput, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("error getting duration: %w", err)
	}

	totalDuration, err := strconv.ParseFloat(strings.TrimSpace(string(durationOutput)), 64)
	if err != nil {
		return 0, fmt.Errorf("error parsing duration: %w", err)
	}

	return totalDuration, nil
}

func attachFile(e *handler.CommandEvent, filePath string) error {
	file, err := os.Open(filePath)
	if err != nil {
		utils.HandleError(e, "Error while opening file", err.Error())
		return err
	}
	defer file.Close()

	outputFileName := filepath.Base(filePath)
	// mkv files don't play on Discord by default, but if we attach them as .webm they'll play
	if strings.EqualFold(filepath.Ext(outputFileName), ".mkv") {
		base := strings.TrimSuffix(outputFileName, filepath.Ext(outputFileName))
		outputFileName = base + ".webm"
	}

	_, err = e.UpdateInteractionResponse(discord.NewMessageUpdate().
		WithContent("").
		AddFile(outputFileName, filePath, file))
	if err != nil {
		return err
	}

	utils.UpdateStatistics("video_downloads")

	return nil
}

func getFileSizeMB(filePath string) (float64, error) {
	info, err := os.Stat(filePath)

	if err != nil {
		return 0, fmt.Errorf("error getting file info: %w", err)
	}

	return float64(info.Size()) / (1024 * 1024), nil
}

func calculateExpiryHours(fileSizeMB float64) int {
	const (
		yMin = 2.0
		yMax = 18.0
	)

	sigmoid1 := 1.0 / (1.0 + math.Exp(0.15*(fileSizeMB-20)))
	sigmoid2 := 1.0 / (1.0 + math.Exp(-0.2*(fileSizeMB-80)))
	days := yMin + (yMax-yMin)*((sigmoid1-sigmoid2+0.5)/1.5)

	if days < yMin {
		days = yMin
	}

	return int(math.Round(days * 24))
}

type pepoLandResponse struct {
	URL string `json:"url"`
}

func uploadToPepoLand(filePath string, apiKey string, expiryHours int) (string, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return "", fmt.Errorf("error opening file: %w", err)
	}
	defer file.Close()

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	part, err := writer.CreateFormFile("file", filepath.Base(filePath))
	if err != nil {
		return "", fmt.Errorf("error creating form file: %w", err)
	}

	if _, err = io.Copy(part, file); err != nil {
		return "", fmt.Errorf("error copying file data: %w", err)
	}

	if err = writer.WriteField("expires", strconv.Itoa(expiryHours)); err != nil {
		return "", fmt.Errorf("error writing expires field: %w", err)
	}

	if err = writer.Close(); err != nil {
		return "", fmt.Errorf("error closing multipart writer: %w", err)
	}

	req, err := http.NewRequest("POST", pepoLandURL, body)
	if err != nil {
		return "", fmt.Errorf("error creating request: %w", err)
	}

	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-API-Key", apiKey)

	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("error uploading file: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("upload failed with status %d: %s", resp.StatusCode, string(respBody))
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("error reading upload response: %w", err)
	}

	var result pepoLandResponse
	if err = json.Unmarshal(respBody, &result); err == nil && result.URL != "" {
		return result.URL, nil
	}

	if text := strings.TrimSpace(string(respBody)); text != "" {
		return text, nil
	}

	return "", fmt.Errorf("upload succeeded but no URL returned")
}

func handleSpecialScenarios(e *handler.CommandEvent, url string) (string, error) {
	if strings.HasPrefix(url, "https://ylilauta.org/file/") {
		parts := strings.Split(url, "/")
		if len(parts) == 0 {
			utils.HandleError(e, "Invalid URL format", "Invalid URL format")
			return "", fmt.Errorf("invalid URL format")
		}

		fileID := parts[len(parts)-1]

		if len(fileID) < 4 {
			utils.HandleError(e, "File ID is too short", "File ID is too short")
			return "", fmt.Errorf("file ID is too short")
		}

		subPath := fmt.Sprintf("%s/%s", fileID[:2], fileID[2:4])

		newURL := fmt.Sprintf("https://i.ylilauta.org/%s/%s-apple.mp4", subPath, fileID)

		url = newURL
	}

	if strings.HasPrefix(url, "https://i.ylilauta.org/") {
		parts := strings.Split(url, "/")
		if len(parts) == 0 {
			utils.HandleError(e, "Invalid URL format", "Invalid URL format")
			return "", fmt.Errorf("invalid URL format")
		}

		filename := parts[len(parts)-1]
		if !strings.HasSuffix(filename, "-apple.mp4") {
			filename = strings.TrimSuffix(filename, ".mp4") + "-apple.mp4"

			parts[len(parts)-1] = filename
			newURL := strings.Join(parts, "/")

			url = newURL
		}
	}

	return url, nil
}
